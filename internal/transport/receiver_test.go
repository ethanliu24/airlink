package transport

import (
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/security/models"
	"airlink/internal/transfer"

	"airlink/internal/wire"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const receiverTestTimeout = 2 * time.Second

func newReceiverAuthStream(
	t *testing.T,
	remotePeerID string,
	version uint32,
) (*mockStream, *bytes.Buffer, *mockStreamState) {
	t.Helper()

	incoming := &bytes.Buffer{}

	require.NoError(t, wire.WriteMessage(incoming, &models.PeerHello{
		PeerId:          remotePeerID,
		ProtocolVersion: version,
	}))

	reader := bytes.NewReader(incoming.Bytes())
	outgoing := &bytes.Buffer{}

	state := &mockStreamState{}

	stream := &mockStream{
		readFunc:  reader.Read,
		writeFunc: outgoing.Write,

		closeFunc: func() error {
			state.closed = true
			return nil
		},

		abortFunc: func() {},

		setDeadlineFunc: func(deadline time.Time) error {
			state.deadlineSet = true
			state.deadline = deadline
			return nil
		},
	}

	return stream, outgoing, state
}

func newReceiverTLSState(t *testing.T) (*security.Identity, tls.ConnectionState) {
	t.Helper()

	identity, err := security.GenerateIdentity()
	require.NoError(t, err)

	cert := identity.TLSCertificate().Leaf
	require.NotNil(t, cert)

	return identity, tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{cert},
	}
}

var discardTransportTestLogger = slog.New(slog.DiscardHandler)

func TestNewReceiver(t *testing.T) {
	t.Parallel()

	transport := &quic.Transport{}

	receive := func(transfer.TransferStream, *security.PeerIdentity) (metadata.TransferId, error) {
		return "transfer-123", nil
	}

	transportReceiver := NewReceiver(context.Background(), "test", transport, receive, allowTestPeer, nil, nil, nil)
	receiver, ok := transportReceiver.(*receiver)

	require.True(t, ok)
	require.NotNil(t, receiver)
	require.NotNil(t, receiver.listen)
	require.NotNil(t, receiver.receive)
	require.NotNil(t, receiver.conns)
	assert.Nil(t, receiver.listener)
	assert.False(t, receiver.isListening)
	assert.Empty(t, receiver.conns)
}

func TestHandleStream(t *testing.T) {
	t.Parallel()

	t.Run("delegates stream to manager", func(t *testing.T) {
		t.Parallel()

		stream := &mockStream{}

		received := make(chan transfer.TransferStream, 1)

		receiver := &receiver{
			receive: func(got transfer.TransferStream, _ *security.PeerIdentity) (metadata.TransferId, error) {
				received <- got
				return "transfer-123", nil
			},
		}

		receiver.handleStream(stream, nil)

		select {
		case got := <-received:
			assert.Same(t, stream, got)
		case <-time.After(receiverTestTimeout):
			t.Fatal("receive callback was not called")
		}
	})

	t.Run("delegates stream even when manager returns error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("manager receive failed")
		stream := &mockStream{}

		called := false

		receiver := &receiver{
			logger: discardTransportTestLogger,
			receive: func(got transfer.TransferStream, _ *security.PeerIdentity) (metadata.TransferId, error) {
				assert.Same(t, stream, got)
				called = true
				return "", expectedErr
			},
		}

		// handleStream delegates the stream. The manager owns
		// handling errors and stream cleanup.
		receiver.handleStream(stream, nil)

		assert.True(t, called)
	})
}

func TestHandleConnection(t *testing.T) {
	t.Parallel()

	t.Run("removes connection after stream accept error", func(t *testing.T) {
		t.Parallel()

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				return nil, errors.New("connection closed")
			},
			closeWithErrFunc: func(
				quic.ApplicationErrorCode,
				string,
			) error {
				return nil
			},
		}

		receiver := &receiver{
			logger: discardTransportTestLogger,
			conns: map[Conn]struct{}{
				conn: {},
			},
		}

		receiver.handleConnection(context.Background(), conn, nil)

		receiver.mu.Lock()
		_, exists := receiver.conns[conn]
		receiver.mu.Unlock()

		assert.False(t, exists)
	})

	t.Run("closes connection normally", func(t *testing.T) {
		t.Parallel()

		var output bytes.Buffer
		closeCalled := make(chan struct{})

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				return nil, &quic.ApplicationError{Remote: true, ErrorCode: 0}
			},
			closeWithErrFunc: func(
				code quic.ApplicationErrorCode,
				msg string,
			) error {
				assert.Equal(t, quic.ApplicationErrorCode(0), code)
				assert.Equal(t, "receiver connection closed normally", msg)

				close(closeCalled)
				return nil
			},
		}

		receiver := &receiver{
			logger: slog.New(slog.NewJSONHandler(&output, nil)),
			conns: map[Conn]struct{}{
				conn: {},
			},
		}

		receiver.handleConnection(context.Background(), conn, nil)

		select {
		case <-closeCalled:
		case <-time.After(receiverTestTimeout):
			t.Fatal("connection was not closed")
		}

		receiver.mu.Lock()
		_, exists := receiver.conns[conn]
		receiver.mu.Unlock()

		assert.False(t, exists)
		assert.Empty(t, output.String())
	})

	t.Run("delegates accepted streams", func(t *testing.T) {
		t.Parallel()

		stream := &mockStream{}
		received := make(chan transfer.TransferStream, 1)

		acceptCalls := 0

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				acceptCalls++

				if acceptCalls == 1 {
					return stream, nil
				}

				return nil, errors.New("connection closed")
			},
			closeWithErrFunc: func(
				quic.ApplicationErrorCode,
				string,
			) error {
				return nil
			},
		}

		receiver := &receiver{
			logger: discardTransportTestLogger,
			conns:  make(map[Conn]struct{}),
			receive: func(got transfer.TransferStream, _ *security.PeerIdentity) (metadata.TransferId, error) {
				received <- got
				return "transfer-123", nil
			},
		}

		receiver.conns[conn] = struct{}{}

		receiver.handleConnection(context.Background(), conn, nil)

		select {
		case got := <-received:
			assert.Same(t, stream, got)
		case <-time.After(receiverTestTimeout):
			t.Fatal("accepted stream was not delegated")
		}

		assert.Equal(t, 2, acceptCalls)

		receiver.mu.Lock()
		_, exists := receiver.conns[conn]
		receiver.mu.Unlock()

		assert.False(t, exists)
	})
}

func TestReceiverAuthenticatePeer(t *testing.T) {
	t.Parallel()

	t.Run("successful authentication", func(t *testing.T) {
		t.Parallel()

		remoteID := metadata.PeerId(testRemotePeerID)
		localID := metadata.PeerId(testLocalPeerID)

		identity, connectionState := newReceiverTLSState(t)

		authStream, outgoing, streamState := newReceiverAuthStream(
			t,
			string(remoteID),
			metadata.HelloProtocolVersion,
		)

		acceptCalls := 0

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				acceptCalls++
				return authStream, nil
			},
			connectionStateFunc: func() tls.ConnectionState {
				return connectionState
			},
		}

		receiver := &receiver{
			id: localID,
		}

		remote, err := receiver.authenticatePeer(context.Background(), conn)

		require.NoError(t, err)
		require.NotNil(t, remote)

		assert.Equal(t, remoteID, remote.PeerID())
		assert.Equal(t, identity.Fingerprint(), remote.Fingerprint())
		assert.Equal(t, 1, acceptCalls)

		// Verify authentication stream lifecycle.
		assert.True(t, streamState.closed)
		assert.True(t, streamState.deadlineSet)
		assert.False(t, streamState.deadline.IsZero())

		// Verify the receiver sent its own PeerHello.
		var sentHello models.PeerHello

		require.NoError(t, wire.ReadMessage(outgoing, &sentHello))

		assert.Equal(t, string(localID), sentHello.GetPeerId())
		assert.Equal(t, metadata.HelloProtocolVersion, sentHello.GetProtocolVersion())
	})

	t.Run("accept stream error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("accept authentication stream failed")

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				return nil, expectedErr
			},
		}

		receiver := &receiver{
			id: metadata.PeerId("local-peer"),
		}

		remote, err := receiver.authenticatePeer(context.Background(), conn)

		require.ErrorIs(t, err, expectedErr)
		assert.Nil(t, remote)
	})

	t.Run("set deadline error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("set deadline failed")

		authStream := &mockStream{
			closeFunc: func() error {
				return nil
			},
			setDeadlineFunc: func(time.Time) error {
				return expectedErr
			},
		}

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				return authStream, nil
			},
		}

		receiver := &receiver{
			id: metadata.PeerId("local-peer"),
		}

		remote, err := receiver.authenticatePeer(context.Background(), conn)

		require.ErrorIs(t, err, expectedErr)
		assert.Nil(t, remote)
	})

	t.Run("invalid remote hello", func(t *testing.T) {
		t.Parallel()

		_, connectionState := newReceiverTLSState(t)

		authStream, _, streamState := newReceiverAuthStream(
			t,
			testRemotePeerID,
			metadata.HelloProtocolVersion+1,
		)

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				return authStream, nil
			},
			connectionStateFunc: func() tls.ConnectionState {
				return connectionState
			},
		}

		receiver := &receiver{
			id: metadata.PeerId(testLocalPeerID),
		}

		remote, err := receiver.authenticatePeer(context.Background(), conn)

		require.Error(t, err)
		assert.ErrorContains(t, err, "unsupported peer protocol version")
		assert.Nil(t, remote)
		assert.True(t, streamState.closed)
	})

	t.Run("missing remote certificate", func(t *testing.T) {
		t.Parallel()

		authStream, _, streamState := newReceiverAuthStream(
			t,
			testRemotePeerID,
			metadata.HelloProtocolVersion,
		)

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				return authStream, nil
			},
			connectionStateFunc: func() tls.ConnectionState {
				return tls.ConnectionState{}
			},
		}

		receiver := &receiver{
			id: metadata.PeerId(testLocalPeerID),
		}

		remote, err := receiver.authenticatePeer(context.Background(), conn)

		require.Error(t, err)
		assert.ErrorContains(t, err, "no peer certificates presented")
		assert.Nil(t, remote)
		assert.True(t, streamState.closed)
	})
}

func TestReceiverListen(t *testing.T) {
	t.Parallel()

	t.Run("listen error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("listen failed")

		receiver := &receiver{
			logger:   discardTransportTestLogger,
			lifetime: context.Background(),
			listen: func(*tls.Config, *quic.Config) (Listener, error) {
				return nil, expectedErr
			},
		}

		t.Cleanup(receiver.CleanUp)
		err := receiver.Listen(&tls.Config{}, &quic.Config{})

		require.ErrorIs(t, err, expectedErr)
		assert.Nil(t, receiver.listener)
	})

	t.Run("success starts listener accept loop", func(t *testing.T) {
		t.Parallel()

		acceptCalled := make(chan struct{}, 1)

		listener := &mockListener{
			acceptFunc: func(ctx context.Context) (Conn, error) {
				acceptCalled <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			},
			closeFunc: func() error {
				return nil
			},
		}

		receiver := &receiver{
			logger:   discardTransportTestLogger,
			lifetime: context.Background(),
			listen: func(*tls.Config, *quic.Config) (Listener, error) {
				return listener, nil
			},
		}

		t.Cleanup(receiver.CleanUp)
		err := receiver.Listen(&tls.Config{}, &quic.Config{})

		require.NoError(t, err)

		receiver.mu.Lock()
		storedListener := receiver.listener
		isListening := receiver.isListening
		receiver.mu.Unlock()

		assert.Same(t, listener, storedListener)
		assert.True(t, isListening)

		select {
		case <-acceptCalled:
		case <-time.After(receiverTestTimeout):
			t.Fatal("listener accept loop did not start")
		}
	})

	t.Run("errors if listener is already listening", func(t *testing.T) {
		t.Parallel()

		acceptCalled := make(chan struct{}, 1)
		listenCalls := 0

		listener := &mockListener{
			acceptFunc: func(ctx context.Context) (Conn, error) {
				acceptCalled <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			},
			closeFunc: func() error {
				return nil
			},
		}

		receiver := &receiver{
			logger:   discardTransportTestLogger,
			lifetime: context.Background(),
			listen: func(*tls.Config, *quic.Config) (Listener, error) {
				listenCalls++
				return listener, nil
			},
		}

		t.Cleanup(receiver.CleanUp)
		err := receiver.Listen(&tls.Config{}, &quic.Config{})
		require.NoError(t, err)

		err = receiver.Listen(&tls.Config{}, &quic.Config{})

		require.ErrorIs(t, err, ReceiverAlreadyListeningError)
		assert.Equal(t, 1, listenCalls)

		select {
		case <-acceptCalled:
		case <-time.After(receiverTestTimeout):
			t.Fatal("listener accept loop did not start")
		}
	})

	t.Run("can listen again after cleanup", func(t *testing.T) {
		t.Parallel()

		firstAcceptCalled := make(chan struct{}, 1)
		secondAcceptCalled := make(chan struct{}, 1)

		firstListener := &mockListener{
			acceptFunc: func(ctx context.Context) (Conn, error) {
				firstAcceptCalled <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			},
			closeFunc: func() error {
				return nil
			},
		}

		secondListener := &mockListener{
			acceptFunc: func(ctx context.Context) (Conn, error) {
				secondAcceptCalled <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			},
			closeFunc: func() error {
				return nil
			},
		}

		listenCalls := 0

		receiver := &receiver{
			logger:   discardTransportTestLogger,
			lifetime: context.Background(),
			listen: func(*tls.Config, *quic.Config) (Listener, error) {
				listenCalls++

				if listenCalls == 1 {
					return firstListener, nil
				}

				return secondListener, nil
			},
		}

		t.Cleanup(receiver.CleanUp)
		require.NoError(t, receiver.Listen(&tls.Config{}, &quic.Config{}))

		select {
		case <-firstAcceptCalled:
		case <-time.After(receiverTestTimeout):
			t.Fatal("first listener accept loop did not start")
		}

		receiver.CleanUp()

		receiver.mu.Lock()
		isListening := receiver.isListening
		receiver.mu.Unlock()

		assert.False(t, isListening)

		require.NoError(t, receiver.Listen(&tls.Config{}, &quic.Config{}))

		receiver.mu.Lock()
		storedListener := receiver.listener
		receiver.mu.Unlock()

		assert.Same(t, secondListener, storedListener)

		select {
		case <-secondAcceptCalled:
		case <-time.After(receiverTestTimeout):
			t.Fatal("second listener accept loop did not start")
		}
	})
}

func TestReceiverReceive(t *testing.T) {
	t.Parallel()

	t.Run("passes authenticated peer to receive callback", func(t *testing.T) {
		t.Parallel()

		localID := metadata.PeerId(testLocalPeerID)

		identity, connectionState := newReceiverTLSState(t)

		authStream, outgoing, authState := newReceiverAuthStream(
			t,
			testRemotePeerID,
			metadata.HelloProtocolVersion,
		)

		stream := &mockStream{}
		type receivedTransfer struct {
			stream transfer.TransferStream
			peer   *security.PeerIdentity
		}
		received := make(chan receivedTransfer, 1)
		releaseHandler := make(chan struct{})
		var releaseOnce sync.Once
		release := func() { releaseOnce.Do(func() { close(releaseHandler) }) }
		defer release()
		connectionClosed := make(chan struct{})

		var (
			acceptMu    sync.Mutex
			acceptCalls int
		)

		var closeOnce sync.Once

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				acceptMu.Lock()
				acceptCalls++
				call := acceptCalls
				acceptMu.Unlock()

				switch call {
				case 1:
					// First accepted stream must be the authentication stream.
					return authStream, nil

				case 2:
					return stream, nil

				case 3:
					<-releaseHandler
					return nil, errors.New("connection closed")

				default:
					return nil, errors.New("unexpected stream accept")
				}
			},
			connectionStateFunc: func() tls.ConnectionState {
				return connectionState
			},
			closeWithErrFunc: func(
				quic.ApplicationErrorCode,
				string,
			) error {
				closeOnce.Do(func() {
					close(connectionClosed)
				})

				return nil
			},
		}

		listenerAcceptCalls := 0

		listener := &mockListener{
			acceptFunc: func(context.Context) (Conn, error) {
				listenerAcceptCalls++

				if listenerAcceptCalls == 1 {
					return conn, nil
				}

				return nil, errors.New("listener closed")
			},
		}

		receiver := &receiver{
			logger:         discardTransportTestLogger,
			id:             localID,
			conns:          make(map[Conn]struct{}),
			checkPeerTrust: allowTestPeer,
			receive: func(stream transfer.TransferStream, peer *security.PeerIdentity) (metadata.TransferId, error) {
				received <- receivedTransfer{stream: stream, peer: peer}
				return "transfer-123", nil
			},
		}

		// The accept loop returns when the mock listener closes.
		// handleConnection remains blocked until releaseHandler.
		receiver.receiveLoop(context.Background(), listener)

		select {
		case got := <-received:
			assert.Same(t, stream, got.stream)
			require.NotNil(t, got.peer)
			assert.Equal(t, testRemotePeerID, got.peer.PeerID())
			assert.Equal(t, identity.Fingerprint(), got.peer.Fingerprint())
		case <-time.After(receiverTestTimeout):
			t.Fatal("receive callback was not called after authentication")
		}

		// Verify that the connection was registered after authentication.
		receiver.mu.Lock()
		_, exists := receiver.conns[conn]
		receiver.mu.Unlock()

		require.True(t, exists)

		// Verify authentication stream was closed.
		assert.True(t, authState.closed)
		assert.True(t, authState.deadlineSet)

		// Verify the local identity was sent.
		var sentHello models.PeerHello

		require.NoError(t, wire.ReadMessage(outgoing, &sentHello))

		assert.Equal(t, string(localID), sentHello.GetPeerId())
		assert.Equal(t, metadata.HelloProtocolVersion, sentHello.GetProtocolVersion())

		// Avoid leaking the handler goroutine.
		release()

		select {
		case <-connectionClosed:
		case <-time.After(receiverTestTimeout):
			t.Fatal("connection handler did not close connection")
		}

		require.Eventually(t, func() bool {
			receiver.mu.Lock()
			defer receiver.mu.Unlock()

			_, exists := receiver.conns[conn]
			return !exists
		}, receiverTestTimeout, time.Millisecond)
	})

	t.Run("rejects connection when authentication fails", func(t *testing.T) {
		t.Parallel()

		_, connectionState := newReceiverTLSState(t)

		authStream, _, authState := newReceiverAuthStream(
			t,
			"remote-peer",
			metadata.HelloProtocolVersion+1,
		)

		connectionClosed := make(chan struct{}, 1)
		acceptCalls := 0

		conn := &mockConn{
			acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
				acceptCalls++
				return authStream, nil
			},

			connectionStateFunc: func() tls.ConnectionState {
				return connectionState
			},

			closeWithErrFunc: func(
				quic.ApplicationErrorCode,
				string,
			) error {
				connectionClosed <- struct{}{}
				return nil
			},
		}

		listenerAcceptCalls := 0

		listener := &mockListener{
			acceptFunc: func(context.Context) (Conn, error) {
				listenerAcceptCalls++

				if listenerAcceptCalls == 1 {
					return conn, nil
				}

				return nil, errors.New("listener closed")
			},
		}

		receiver := &receiver{
			logger: discardTransportTestLogger,
			id:     metadata.PeerId("local-peer"),
			conns:  make(map[Conn]struct{}),
		}

		receiver.receiveLoop(context.Background(), listener)

		select {
		case <-connectionClosed:
		case <-time.After(receiverTestTimeout):
			t.Fatal("connection was not closed after authentication failure")
		}

		// Failed authentication must not register the connection.
		receiver.mu.Lock()
		_, exists := receiver.conns[conn]
		receiver.mu.Unlock()

		assert.False(t, exists)

		// handleConnection must never start.
		assert.Equal(t, 1, acceptCalls)

		// Authentication stream must still be cleaned up.
		assert.True(t, authState.closed)
		assert.True(t, authState.deadlineSet)
	})
}

func TestReceiverChecksPeerBeforeAcceptingFileStream(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		trustErr error
	}{
		{name: "unknown peer allowed"},
		{name: "matching key allowed"},
		{name: "changed key rejected", trustErr: &security.PeerFingerprintChangedError{PeerId: testRemotePeerID}},
		{name: "unreadable trust store rejected", trustErr: fmt.Errorf("%w: private path", security.ErrPeerTrustLookup)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			identity, state := newReceiverTLSState(t)
			authStream, _, authState := newReceiverAuthStream(t, testRemotePeerID, metadata.HelloProtocolVersion)
			fileStream := &mockStream{}
			fileAccepted := false
			sent := make(chan transfer.TransferStream, 1)
			closed := make(chan string, 1)
			calls := 0

			conn := &mockConn{
				acceptStreamFunc: func(context.Context) (transfer.TransferStream, error) {
					calls++
					switch calls {
					case 1:
						return authStream, nil
					case 2:
						fileAccepted = true
						return fileStream, nil
					default:
						return nil, errors.New("no more streams")
					}
				},
				connectionStateFunc: func() tls.ConnectionState { return state },
				closeWithErrFunc: func(_ quic.ApplicationErrorCode, reason string) error {
					closed <- reason
					return nil
				},
			}
			listenerAccepted := false
			listener := &mockListener{acceptFunc: func(context.Context) (Conn, error) {
				if listenerAccepted {
					return nil, errors.New("no more connections")
				}
				listenerAccepted = true
				return conn, nil
			}}
			checks := 0
			var output bytes.Buffer
			var changed []metadata.PeerId
			r := &receiver{
				logger: slog.New(slog.NewJSONHandler(&output, nil)),
				id:     testLocalPeerID,
				conns:  make(map[Conn]struct{}),
				trustChanged: func(id metadata.PeerId) {
					changed = append(changed, id)
				},
				checkPeerTrust: func(peer *security.PeerIdentity) error {
					checks++
					assert.Equal(t, testRemotePeerID, peer.PeerID())
					assert.Equal(t, identity.Fingerprint(), peer.Fingerprint())
					assert.False(t, fileAccepted)
					return tc.trustErr
				},
				receive: func(stream transfer.TransferStream, _ *security.PeerIdentity) (metadata.TransferId, error) {
					sent <- stream
					return "transfer-123", nil
				},
			}

			r.receiveLoop(context.Background(), listener)
			require.Equal(t, 1, checks)
			assert.True(t, authState.closed)

			select {
			case reason := <-closed:
				if tc.trustErr != nil {
					assert.Equal(t, "peer trust check failed", reason)
					assert.False(t, fileAccepted)
					assert.Empty(t, sent)
					assert.Empty(t, r.conns)
					if _, changedFingerprint := errors.AsType[*security.PeerFingerprintChangedError](tc.trustErr); changedFingerprint {
						assert.Equal(t, []metadata.PeerId{testRemotePeerID}, changed)
						assert.Empty(t, output.String())
					} else {
						assert.Empty(t, changed)
						assert.Contains(t, output.String(), "\"code\":\"trust_lookup_failed\"")
						assert.NotContains(t, output.String(), "private path")
					}
					return
				}
				assert.True(t, fileAccepted)
			case <-time.After(receiverTestTimeout):
				t.Fatal("connection was never closed")
			}
			select {
			case stream := <-sent:
				assert.Same(t, fileStream, stream)
			case <-time.After(receiverTestTimeout):
				t.Fatal("file stream was never handed to the transfer manager")
			}
		})
	}
}

func TestReceiverCleanup(t *testing.T) {
	t.Parallel()

	t.Run("nil resources do not panic", func(t *testing.T) {
		t.Parallel()

		receiver := &receiver{}

		assert.NotPanics(t, func() {
			receiver.CleanUp()
		})
	})

	t.Run("closes listener and clears listening state", func(t *testing.T) {
		t.Parallel()

		closed := false

		listener := &mockListener{
			closeFunc: func() error {
				closed = true
				return nil
			},
			acceptFunc: func(context.Context) (Conn, error) {
				return nil, errors.New("unexpected accept")
			},
		}

		receiver := &receiver{
			listener:    listener,
			isListening: true,
		}

		receiver.CleanUp()

		assert.True(t, closed)
		assert.Nil(t, receiver.listener)
		assert.False(t, receiver.isListening)
	})

	t.Run("closes active connections", func(t *testing.T) {
		t.Parallel()

		var (
			mu                sync.Mutex
			closedConnections []Conn
		)

		conn1 := &mockConn{}
		conn2 := &mockConn{}

		conn1.closeWithErrFunc = func(
			code quic.ApplicationErrorCode,
			msg string,
		) error {
			assert.Equal(t, quic.ApplicationErrorCode(1), code)
			assert.Equal(t, "receiver tearing down", msg)

			mu.Lock()
			closedConnections = append(closedConnections, conn1)
			mu.Unlock()

			return nil
		}

		conn2.closeWithErrFunc = func(
			code quic.ApplicationErrorCode,
			msg string,
		) error {
			assert.Equal(t, quic.ApplicationErrorCode(1), code)
			assert.Equal(t, "receiver tearing down", msg)

			mu.Lock()
			closedConnections = append(closedConnections, conn2)
			mu.Unlock()

			return nil
		}

		receiver := &receiver{
			conns: map[Conn]struct{}{
				conn1: {},
				conn2: {},
			},
		}

		receiver.CleanUp()

		mu.Lock()
		assert.ElementsMatch(t, []Conn{conn1, conn2}, closedConnections)
		mu.Unlock()

		assert.Empty(t, receiver.conns)
	})
}
