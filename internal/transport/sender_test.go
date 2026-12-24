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
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const senderTestIP = "127.0.0.1"

var tlsConfig *tls.Config = security.GenerateTestTLSConfig()
var quicConfig *quic.Config = getTestQuicConfig()

func senderTestAddr() net.Addr {
	return &net.UDPAddr{
		IP:   net.ParseIP(senderTestIP),
		Port: 54321,
	}
}

func getTestQuicConfig() *quic.Config {
	return &quic.Config{
		MaxIdleTimeout:  30 * time.Second,
		KeepAlivePeriod: 15 * time.Second,
	}
}

func mockDialErr(_ context.Context, _ net.Addr, _ *tls.Config, _ *quic.Config) (Conn, error) {
	return nil, errors.New("mock dial connection failed")
}

func newSenderAuthStream(
	t *testing.T,
	remotePeerID string,
	version uint32,
) (*mockStream, *bytes.Buffer, *mockStreamState) {
	t.Helper()

	// Prepare the simulated remote response.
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

func newSenderTLSState(t *testing.T) (*security.Identity, tls.ConnectionState) {
	t.Helper()

	identity, err := security.GenerateIdentity()
	require.NoError(t, err)

	cert := identity.TLSCertificate().Leaf

	return identity, tls.ConnectionState{
		PeerCertificates: []*x509.Certificate{cert},
	}
}

// Exercise the transport's stream setup before invoking a mocked manager.
func sendOnStream(send func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error)) transfer.SendFunc {
	return func(ctx context.Context, request transfer.SendRequest, open transfer.OpenSendStreamFunc) (metadata.TransferId, error) {
		stream, complete, err := open(ctx, request)
		if err != nil {
			return "", err
		}
		id, err := send(ctx, stream, request.FilePath, complete)
		if err != nil {
			complete(err)
		}
		return id, err
	}
}

func newTestSender(t *testing.T, s *sender) *sender {
	t.Helper()

	s.ctx, s.cancel = context.WithCancel(context.Background())
	t.Cleanup(s.cancel)

	if s.conns == nil {
		s.conns = make(map[Conn]struct{})
	}

	if s.send == nil {
		s.send = sendOnStream(func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
			return "", errors.New("unexpected transfer stream")
		})
	}

	s.logger = discardTransportTestLogger

	return s
}

func TestNewSender(t *testing.T) {
	t.Parallel()

	transport := &quic.Transport{}

	send := func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
		return "transfer-123", nil
	}

	transportSender := NewSender(
		"test",
		transport,
		sendOnStream(send),
		allowTestPeer,
		nil,
	)

	sender, ok := transportSender.(*sender)

	require.True(t, ok)
	require.NotNil(t, sender)
	require.NotNil(t, sender.dial)
	require.NotNil(t, sender.conns)
	require.NotNil(t, sender.send)

	assert.Empty(t, sender.conns)
}

func TestSend(t *testing.T) {
	t.Parallel()

	t.Run("dial error", func(t *testing.T) {
		t.Parallel()

		addr := senderTestAddr().(*net.UDPAddr)

		sendCalled := false

		sender := newTestSender(t, &sender{
			dial: mockDialErr,

			send: sendOnStream(func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
				sendCalled = true
				return "", nil
			}),
		})

		id, err := sender.Send(testRemotePeerID, addr, "test.txt", tlsConfig, quicConfig)

		require.Error(t, err)
		assert.Empty(t, id)
		assert.ErrorContains(t, err, "dial peer: mock dial connection failed")
		assert.Empty(t, sender.conns)
		assert.False(t, sendCalled)
	})

	t.Run("authentication stream error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("open authentication stream failed")

		closeCalled := make(chan struct{}, 1)
		sendCalled := make(chan struct{}, 1)

		conn := &mockConn{
			openStreamSyncFunc: func(
				context.Context,
			) (transfer.TransferStream, error) {
				return nil, expectedErr
			},
			closeWithErrFunc: func(
				quic.ApplicationErrorCode,
				string,
			) error {
				closeCalled <- struct{}{}
				return nil
			},
		}

		sender := newTestSender(t, &sender{
			id: metadata.PeerId("sender-peer"),
			dial: func(
				context.Context,
				net.Addr,
				*tls.Config,
				*quic.Config,
			) (Conn, error) {
				return conn, nil
			},

			send: sendOnStream(func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
				sendCalled <- struct{}{}
				return "", nil
			}),
		})

		id, err := sender.Send(
			testRemotePeerID,
			senderTestAddr().(*net.UDPAddr),
			"test.txt",
			tlsConfig,
			quicConfig,
		)

		require.ErrorIs(t, err, expectedErr)
		assert.Empty(t, id)
		assert.Empty(t, sender.conns)

		select {
		case <-closeCalled:
			// Connection was closed after authentication setup failed.
		default:
			t.Fatal("expected connection to be closed")
		}

		select {
		case <-sendCalled:
			t.Fatal("transfer should not start after authentication failure")
		default:
		}
	})

	t.Run("authentication deadline error", func(t *testing.T) {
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

		closeCalled := make(chan struct{}, 1)

		conn := &mockConn{
			openStreamSyncFunc: func(
				context.Context,
			) (transfer.TransferStream, error) {
				return authStream, nil
			},

			closeWithErrFunc: func(
				quic.ApplicationErrorCode,
				string,
			) error {
				closeCalled <- struct{}{}
				return nil
			},
		}

		sender := newTestSender(t, &sender{
			id: metadata.PeerId("sender-peer"),
			dial: func(
				context.Context,
				net.Addr,
				*tls.Config,
				*quic.Config,
			) (Conn, error) {
				return conn, nil
			},

			send: sendOnStream(func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
				return "", nil
			}),
		})

		id, err := sender.Send(
			testRemotePeerID,
			senderTestAddr().(*net.UDPAddr),
			"test.txt",
			tlsConfig,
			quicConfig,
		)

		require.ErrorIs(t, err, expectedErr)
		assert.Empty(t, id)
		assert.Empty(t, sender.conns)
		assert.True(t, closeCalled != nil)

		select {
		case <-closeCalled:
		default:
			t.Fatal("expected connection to be closed")
		}
	})

	t.Run("peer identity exchange error", func(t *testing.T) {
		t.Parallel()

		remoteIdentity, connectionState := newSenderTLSState(t)
		authStream, _, streamState := newSenderAuthStream(
			t,
			"remote-peer",
			metadata.HelloProtocolVersion+1,
		)

		closeCalled := make(chan struct{}, 1)

		conn := &mockConn{
			openStreamSyncFunc: func(
				context.Context,
			) (transfer.TransferStream, error) {
				return authStream, nil
			},

			connectionStateFunc: func() tls.ConnectionState {
				return connectionState
			},

			closeWithErrFunc: func(
				quic.ApplicationErrorCode,
				string,
			) error {
				closeCalled <- struct{}{}
				return nil
			},
		}

		sendCalled := false

		sender := newTestSender(t, &sender{
			id: metadata.PeerId(testLocalPeerID),
			dial: func(
				context.Context,
				net.Addr,
				*tls.Config,
				*quic.Config,
			) (Conn, error) {
				return conn, nil
			},

			send: sendOnStream(func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
				sendCalled = true
				return "", nil
			}),
		})

		require.NotNil(t, remoteIdentity)

		id, err := sender.Send(
			testRemotePeerID,
			senderTestAddr().(*net.UDPAddr),
			"test.txt",
			tlsConfig,
			quicConfig,
		)

		require.Error(t, err)
		assert.Empty(t, id)
		assert.Contains(t, err.Error(), "unsupported peer protocol version")
		assert.Empty(t, sender.conns)
		assert.False(t, sendCalled)
		assert.True(t, streamState.closed)

		select {
		case <-closeCalled:
		default:
			t.Fatal("expected connection to be closed after exchange failure")
		}
	})

	t.Run("successful identity exchange and transfer delegation", func(t *testing.T) {
		t.Parallel()

		const (
			filename   = "test.txt"
			transferID = "transfer-123"
			localID    = metadata.PeerId(testLocalPeerID)
			remoteID   = metadata.PeerId(testRemotePeerID)
		)

		remoteIdentity, connectionState := newSenderTLSState(t)
		authStream, outgoing, authState := newSenderAuthStream(
			t,
			remoteID,
			metadata.HelloProtocolVersion,
		)

		transferStream := &mockStream{
			closeFunc: func() error {
				return nil
			},
		}

		connCtx, disconnect := context.WithCancel(context.Background())
		defer disconnect()

		expectedConn := &mockConn{
			ctx: connCtx,
			openStreamSyncFunc: func(
				context.Context,
			) (transfer.TransferStream, error) {
				return authStream, nil
			},
			connectionStateFunc: func() tls.ConnectionState {
				return connectionState
			},
			openStreamFunc: func() (transfer.TransferStream, error) {
				return transferStream, nil
			},
			closeWithErrFunc: func(
				code quic.ApplicationErrorCode,
				message string,
			) error {
				t.Errorf("CloseWithError unexpectedly called: %s", message)
				return nil
			},
		}

		type sendCall struct {
			stream   transfer.TransferStream
			filename string
		}

		sendCalled := make(chan sendCall, 1)

		sender := newTestSender(t, &sender{
			id: localID,
			dial: func(
				context.Context,
				net.Addr,
				*tls.Config,
				*quic.Config,
			) (Conn, error) {
				return expectedConn, nil
			},

			checkPeerTrust: allowTestPeer,
			send: sendOnStream(func(
				_ context.Context,
				gotStream transfer.TransferStream,
				gotFilename string,
				_ func(error),
			) (metadata.TransferId, error) {
				sendCalled <- sendCall{
					stream:   gotStream,
					filename: gotFilename,
				}

				return metadata.TransferId(transferID), nil
			}),
		})

		id, err := sender.Send(
			testRemotePeerID,
			senderTestAddr().(*net.UDPAddr),
			filename,
			tlsConfig,
			quicConfig,
		)

		require.NoError(t, err)
		require.Equal(t, transferID, id)

		// Verify authentication stream lifecycle.
		assert.True(t, authState.closed)
		assert.True(t, authState.deadlineSet)
		assert.False(t, authState.deadline.IsZero())

		// Verify outgoing PeerHello.
		var hello models.PeerHello
		require.NoError(t, wire.ReadMessage(outgoing, &hello))

		assert.Equal(t, string(localID), hello.GetPeerId())
		assert.Equal(t, metadata.HelloProtocolVersion, hello.GetProtocolVersion())

		// Verify remote identity was available in the TLS state.
		assert.NotNil(t, remoteIdentity)

		select {
		case call := <-sendCalled:
			assert.Same(t, transferStream, call.stream)
			assert.Equal(t, filename, call.filename)
		default:
			t.Fatal("Send returned before delegating to the transfer manager")
		}

		sender.mu.Lock()
		_, exists := sender.conns[expectedConn]
		sender.mu.Unlock()
		require.True(t, exists)

		disconnect()
		require.Eventually(t, func() bool {
			sender.mu.Lock()
			defer sender.mu.Unlock()

			return len(sender.conns) == 0
		}, receiverTestTimeout, time.Millisecond)
	})

	t.Run("transfer stream open error", func(t *testing.T) {
		t.Parallel()

		_, connectionState := newSenderTLSState(t)

		authStream, _, _ := newSenderAuthStream(
			t,
			testLocalPeerID,
			metadata.HelloProtocolVersion,
		)

		openAttempted := make(chan struct{}, 1)

		conn := &mockConn{
			openStreamSyncFunc: func(ctx context.Context) (transfer.TransferStream, error) {
				return authStream, nil
			},
			openStreamFunc: func() (transfer.TransferStream, error) {
				openAttempted <- struct{}{}
				return nil, &quic.StreamLimitReachedError{}
			},
			connectionStateFunc: func() tls.ConnectionState {
				return connectionState
			},
		}

		sendCalled := make(chan struct{}, 1)

		sender := newTestSender(t, &sender{
			id: metadata.PeerId(testRemotePeerID),
			dial: func(
				context.Context,
				net.Addr,
				*tls.Config,
				*quic.Config,
			) (Conn, error) {
				return conn, nil
			},

			checkPeerTrust: allowTestPeer,
			send: sendOnStream(func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
				sendCalled <- struct{}{}
				return "", nil
			}),
		})

		addr := senderTestAddr().(*net.UDPAddr)

		id, err := sender.Send(testLocalPeerID, addr, "test.txt", tlsConfig, quicConfig)
		var limitErr *quic.StreamLimitReachedError
		require.ErrorAs(t, err, &limitErr)
		require.Empty(t, id)
		require.Len(t, openAttempted, 1)
		require.Empty(t, sender.conns)

		// Transfer manager should not be called when stream creation fails.
		select {
		case <-sendCalled:
			t.Fatal("send manager called despite stream creation failure")
		default:
		}
	})
}

func TestSendClosesCompletedConnection(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		err          error
		code         quic.ApplicationErrorCode
		cleanupFirst bool
	}{
		{name: "success"},
		{name: "failure", err: errors.New("transfer failed")},
		{name: "canceled", err: context.Canceled, code: ConnectionCancelCode},
		{name: "sender cleanup happened first", err: context.Canceled, code: ConnectionCancelCode, cleanupFirst: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, tlsState := newSenderTLSState(t)
			authStream, _, _ := newSenderAuthStream(t, testRemotePeerID, metadata.HelloProtocolVersion)
			conn := &mockConn{
				openStreamSyncFunc:  func(context.Context) (transfer.TransferStream, error) { return authStream, nil },
				openStreamFunc:      func() (transfer.TransferStream, error) { return &mockStream{}, nil },
				connectionStateFunc: func() tls.ConnectionState { return tlsState },
			}
			var closed []quic.ApplicationErrorCode
			conn.closeWithErrFunc = func(code quic.ApplicationErrorCode, _ string) error {
				closed = append(closed, code)
				return nil
			}
			var onComplete func(error)
			s := newTestSender(t, &sender{
				id:             testLocalPeerID,
				dial:           func(context.Context, net.Addr, *tls.Config, *quic.Config) (Conn, error) { return conn, nil },
				checkPeerTrust: allowTestPeer,
				send: sendOnStream(func(_ context.Context, _ transfer.TransferStream, _ string, complete func(error)) (metadata.TransferId, error) {
					onComplete = complete
					return "transfer-123", nil
				}),
			})
			id, err := s.Send(testRemotePeerID, senderTestAddr().(*net.UDPAddr), "test.txt", tlsConfig, quicConfig)
			require.NoError(t, err)
			require.Equal(t, "transfer-123", id)
			require.NotNil(t, onComplete)
			require.Empty(t, closed)
			require.Len(t, s.conns, 1)

			if tc.cleanupFirst {
				s.CleanUp()
			}
			onComplete(tc.err)
			require.Equal(t, []quic.ApplicationErrorCode{tc.code}, closed)
			require.Empty(t, s.conns)

			s.CleanUp()
			require.Len(t, closed, 1)
		})
	}
}

func TestSendSetupCleanup(t *testing.T) {
	t.Parallel()

	t.Run("closes a connection returned after cleanup", func(t *testing.T) {
		t.Parallel()

		dialing := make(chan struct{})
		closed := make(chan struct{}, 1)
		conn := &mockConn{
			closeWithErrFunc: func(quic.ApplicationErrorCode, string) error {
				closed <- struct{}{}
				return nil
			},
		}

		s := newTestSender(t, &sender{
			dial: func(ctx context.Context, _ net.Addr, _ *tls.Config, _ *quic.Config) (Conn, error) {
				close(dialing)
				<-ctx.Done()
				return conn, nil
			},
		})

		result := make(chan error, 1)
		go func() {
			_, err := s.Send(testRemotePeerID, senderTestAddr().(*net.UDPAddr), "test.txt", tlsConfig, quicConfig)
			result <- err
		}()

		select {
		case <-dialing:
		case <-time.After(receiverTestTimeout):
			t.Fatal("dial did not start")
		}

		s.CleanUp()

		select {
		case err := <-result:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(receiverTestTimeout):
			t.Fatal("setup did not return after cleanup")
		}

		require.Len(t, closed, 1)
		require.Empty(t, s.conns)
	})

	t.Run("cancels in-flight registration and closes its connection", func(t *testing.T) {
		t.Parallel()

		_, tlsState := newSenderTLSState(t)
		authStream, _, _ := newSenderAuthStream(t, testRemotePeerID, metadata.HelloProtocolVersion)
		stream := &mockStream{}
		connClosed := make(chan struct{}, 1)
		conn := &mockConn{
			openStreamSyncFunc:  func(context.Context) (transfer.TransferStream, error) { return authStream, nil },
			openStreamFunc:      func() (transfer.TransferStream, error) { return stream, nil },
			connectionStateFunc: func() tls.ConnectionState { return tlsState },
			closeWithErrFunc: func(quic.ApplicationErrorCode, string) error {
				connClosed <- struct{}{}
				return nil
			},
		}

		registering := make(chan struct{})
		s := newTestSender(t, &sender{
			id: testLocalPeerID,
			dial: func(context.Context, net.Addr, *tls.Config, *quic.Config) (Conn, error) {
				return conn, nil
			},
			checkPeerTrust: allowTestPeer,
			send: sendOnStream(func(ctx context.Context, _ transfer.TransferStream, _ string, _ func(error)) (metadata.TransferId, error) {
				close(registering)
				<-ctx.Done()
				return "", ctx.Err()
			}),
		})

		result := make(chan error, 1)
		go func() {
			_, err := s.Send(testRemotePeerID, senderTestAddr().(*net.UDPAddr), "test.txt", tlsConfig, quicConfig)
			result <- err
		}()

		select {
		case <-registering:
		case <-time.After(receiverTestTimeout):
			t.Fatal("registration did not start")
		}

		s.CleanUp()

		select {
		case err := <-result:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(receiverTestTimeout):
			t.Fatal("registration did not return after cleanup")
		}

		require.Len(t, connClosed, 1)
		require.Empty(t, s.conns)
	})
}

func TestSendChecksPeerBeforeOpeningFileStream(t *testing.T) {
	t.Parallel()

	changedKey := errors.New("fingerprint changed")
	for _, tc := range []struct {
		name       string
		expectedID string
		trustErr   error
		wantErr    string
	}{
		{name: "unknown peer allowed", expectedID: testRemotePeerID},
		{name: "matching key allowed", expectedID: strings.ToUpper(testRemotePeerID)},
		{name: "changed key rejected", expectedID: testRemotePeerID, trustErr: changedKey, wantErr: "fingerprint changed"},
		{name: "unexpected ID rejected", expectedID: "0190a1b2-c3d4-7e5f-8a9b-0123456789ad", wantErr: "unexpected peer ID"},
		{name: "empty expected ID rejected", wantErr: "invalid expected peer ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			identity, state := newSenderTLSState(t)
			authStream, _, authState := newSenderAuthStream(t, strings.ToUpper(testRemotePeerID), metadata.HelloProtocolVersion)
			opened := make(chan struct{}, 1)
			checks := 0
			dials := 0
			var closeReason string
			conn := &mockConn{
				openStreamSyncFunc:  func(context.Context) (transfer.TransferStream, error) { return authStream, nil },
				connectionStateFunc: func() tls.ConnectionState { return state },
				openStreamFunc: func() (transfer.TransferStream, error) {
					opened <- struct{}{}
					return &mockStream{}, nil
				},
				closeWithErrFunc: func(_ quic.ApplicationErrorCode, reason string) error {
					closeReason = reason
					return nil
				},
			}
			sent := make(chan struct{}, 1)
			s := newTestSender(t, &sender{
				id: testLocalPeerID,

				dial: func(context.Context, net.Addr, *tls.Config, *quic.Config) (Conn, error) {
					dials++
					return conn, nil
				},
				checkPeerTrust: func(peer *security.PeerIdentity) error {
					checks++
					assert.Equal(t, testRemotePeerID, peer.PeerID())
					assert.Equal(t, identity.Fingerprint(), peer.Fingerprint())
					assert.Empty(t, opened)
					return tc.trustErr
				},
				send: sendOnStream(func(context.Context, transfer.TransferStream, string, func(error)) (metadata.TransferId, error) {
					sent <- struct{}{}
					return "transfer-123", nil
				}),
			})

			id, err := s.Send(tc.expectedID, senderTestAddr().(*net.UDPAddr), "test.txt", tlsConfig, quicConfig)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.Empty(t, id)
				assert.Empty(t, s.conns)
				assert.Empty(t, opened)
				assert.Empty(t, sent)
				switch {
				case tc.trustErr != nil:
					assert.ErrorIs(t, err, tc.trustErr)
					assert.Equal(t, 1, checks)
					assert.Equal(t, "peer trust check failed", closeReason)
				case tc.expectedID != "":
					assert.Zero(t, checks)
					assert.Equal(t, "unexpected peer ID", closeReason)
				default:
					assert.Zero(t, dials)
					assert.Zero(t, checks)
					return
				}
			} else {
				require.NoError(t, err)
				require.Equal(t, "transfer-123", id)
				require.Equal(t, 1, checks)
				select {
				case <-sent:
				case <-time.After(receiverTestTimeout):
					t.Fatal("file was never handed to the transfer manager")
				}
			}

			assert.Equal(t, 1, dials)
			assert.True(t, authState.closed)
		})
	}
}

func TestCleanup(t *testing.T) {
	t.Parallel()

	var (
		mu                sync.Mutex
		closedConnections []string
	)

	conn1 := &mockConn{
		closeWithErrFunc: func(
			code quic.ApplicationErrorCode,
			msg string,
		) error {
			mu.Lock()
			closedConnections = append(closedConnections, "conn1")
			mu.Unlock()

			assert.Equal(t, ConnectionCancelCode, code)
			assert.Equal(t, "sender shutting down", msg)

			return nil
		},
	}

	conn2 := &mockConn{
		closeWithErrFunc: func(
			code quic.ApplicationErrorCode,
			msg string,
		) error {
			mu.Lock()
			closedConnections = append(closedConnections, "conn2")
			mu.Unlock()

			assert.Equal(t, ConnectionCancelCode, code)
			assert.Equal(t, "sender shutting down", msg)

			return nil
		},
	}

	sender := newTestSender(t, &sender{
		conns: map[Conn]struct{}{conn1: {}, conn2: {}},
	})

	sender.CleanUp()

	assert.Empty(t, sender.conns)

	mu.Lock()
	assert.ElementsMatch(t, []string{"conn1", "conn2"}, closedConnections)
	mu.Unlock()
}

func TestCleanupEmpty(t *testing.T) {
	t.Parallel()

	sender := newTestSender(t, &sender{})

	assert.NotPanics(t, func() {
		sender.CleanUp()
	})

	assert.Empty(t, sender.conns)
}
