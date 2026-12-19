package transport

import (
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"

	"github.com/quic-go/quic-go"
)

var ReceiverAlreadyListeningError = errors.New("receiver is already listening")

type Listener interface {
	Accept(context.Context) (Conn, error)
	Close() error
}

type listenFunc func(*tls.Config, *quic.Config) (Listener, error)

type Receiver interface {
	Listen(*tls.Config, *quic.Config) error
	CleanUp()
}

type receiver struct {
	logger         *slog.Logger
	id             metadata.PeerId
	listen         listenFunc
	receive        transfer.ReceiveFunc
	checkPeerTrust PeerTrustCheckFunc
	listenerFailed func(error)
	trustChanged   func(metadata.PeerId)
	lifetime       context.Context

	lifecycleMu sync.Mutex
	mu          sync.Mutex
	workers     sync.WaitGroup
	ctx         context.Context
	cancel      context.CancelFunc
	listener    Listener
	isListening bool
	stopping    bool
	conns       map[Conn]struct{}
}

func (r *receiver) handleStream(stream transfer.TransferStream, peer *security.PeerIdentity) {
	_, err := r.receive(stream, peer)
	_, changed := errors.AsType[*security.PeerFingerprintChangedError](err)
	switch {
	case err == nil, errors.Is(err, context.Canceled):
	case changed, errors.Is(err, security.ErrPeerTrustLookup):
		r.reportTrustError(peer, err)
	default:
		logging.Failure(r.logger, slog.LevelWarn, "Could not register receive transfer",
			"receive", "transfer_registration_failed", err, slog.String("direction", "receive"))
	}
}

func (r *receiver) reportTrustError(peer *security.PeerIdentity, err error) {
	if _, changed := errors.AsType[*security.PeerFingerprintChangedError](err); changed {
		if r.trustChanged != nil {
			r.trustChanged(peer.PeerID())
		} else {
			logging.Failure(r.logger, slog.LevelWarn, "Trusted peer fingerprint changed",
				"check_peer_trust", "peer_fingerprint_changed", err)
		}
		return
	}

	logging.Failure(r.logger, slog.LevelWarn, "Peer trust lookup failed",
		"check_peer_trust", "trust_lookup_failed", err)
}

func (r *receiver) startWorker(work func()) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.stopping || r.ctx != nil && r.ctx.Err() != nil {
		return false
	}

	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		work()
	}()

	return true
}

func (r *receiver) handleConnection(ctx context.Context, conn Conn, peer *security.PeerIdentity) {
	defer r.closeConnection(ctx, conn, "receiver connection closed normally")

	for {
		stream, err := conn.AcceptStream(ctx)
		if err != nil {
			logging.Failure(r.logger, slog.LevelDebug, "Connection closed", "accept_stream", "connection_closed", err)
			return
		}

		if !r.startWorker(func() { r.handleStream(stream, peer) }) {
			stream.Abort()
			_ = stream.Close()
			return
		}
	}
}

func (r *receiver) authenticatePeer(ctx context.Context, conn Conn) (*security.PeerIdentity, error) {
	ctx, cancel := context.WithTimeout(ctx, metadata.MaxHandshakeTimeoutSeconds)
	defer cancel()

	authStream, err := conn.AcceptStream(ctx)
	if err != nil {
		return nil, fmt.Errorf("accept auth stream: %w", err)
	}

	defer authStream.Close()

	if deadline, ok := ctx.Deadline(); ok {
		if err := authStream.SetDeadline(deadline); err != nil {
			return nil, fmt.Errorf("set auth stream deadline: %w", err)
		}
	}

	peerIdentity, err := exchangePeerIdentity(authStream, r.id, conn.ConnectionState())
	if err != nil {
		return nil, fmt.Errorf("exchange peer identity: %w", err)
	}

	return peerIdentity, nil
}

func (r *receiver) trackConnection(conn Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.stopping || r.ctx != nil && r.ctx.Err() != nil {
		return false
	}

	r.conns[conn] = struct{}{}
	return true
}

func (r *receiver) closeConnection(ctx context.Context, conn Conn, reason string) {
	r.mu.Lock()
	_, tracked := r.conns[conn]
	delete(r.conns, conn)
	r.mu.Unlock()

	if tracked {
		code := quic.ApplicationErrorCode(0)
		if ctx.Err() != nil {
			code = ConnectionCancelCode
			reason = "receiver tearing down"
		}
		r.logCloseError("connection_close_failed", conn.CloseWithError(code, reason))
	}
}

func (r *receiver) receiveLoop(ctx context.Context, listener Listener) {
	for {
		conn, err := listener.Accept(ctx)
		if err != nil {
			r.listenerStopped(listener, err)
			return
		}

		if !r.trackConnection(conn) {
			r.logCloseError("connection_close_failed", conn.CloseWithError(ConnectionCancelCode, "receiver tearing down"))
			return
		}

		peer, err := r.authenticatePeer(ctx, conn)
		if err != nil {
			logging.Failure(r.logger, slog.LevelDebug, "Peer authentication failed",
				"authenticate_peer", "authentication_failed", err)

			r.closeConnection(ctx, conn, "peer identity exchange failed")
			continue
		}

		if err := r.checkPeerTrust(peer); err != nil {
			if ctx.Err() == nil {
				r.reportTrustError(peer, err)
			}

			r.closeConnection(ctx, conn, "peer trust check failed")
			continue
		}

		if !r.startWorker(func() { r.handleConnection(ctx, conn, peer) }) {
			return
		}
	}
}

func (r *receiver) listenerStopped(listener Listener, err error) {
	r.mu.Lock()
	stopping := r.stopping || r.ctx != nil && r.ctx.Err() != nil
	ownsListener := r.listener == listener
	if ownsListener {
		r.listener = nil
		r.isListening = false
	}
	r.mu.Unlock()

	if ownsListener {
		r.logCloseError("listener_close_failed", listener.Close())
	}

	if stopping {
		r.logCloseError("listener_accept_failed", err)
	} else if r.listenerFailed != nil {
		r.listenerFailed(err)
	}
}

func (r *receiver) Listen(tlsConfig *tls.Config, quicConfig *quic.Config) error {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.isListening {
		return ReceiverAlreadyListeningError
	}

	listener, err := r.listen(tlsConfig, quicConfig)
	if err != nil {
		return err
	}

	if r.cancel == nil {
		r.ctx, r.cancel = context.WithCancel(r.lifetime)
	}
	if r.conns == nil {
		r.conns = make(map[Conn]struct{})
	}

	r.isListening = true
	r.stopping = false
	r.listener = listener
	ctx := r.ctx

	r.workers.Add(1)
	go func() {
		defer r.workers.Done()
		r.receiveLoop(ctx, listener)
	}()

	return nil
}

func (r *receiver) CleanUp() {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()

	r.mu.Lock()
	r.stopping = true
	r.isListening = false
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	listener, conns := r.listener, r.conns
	r.listener, r.conns = nil, nil
	r.mu.Unlock()

	if listener != nil {
		r.logCloseError("listener_close_failed", listener.Close())
	}

	for conn := range conns {
		r.logCloseError("connection_close_failed", conn.CloseWithError(ConnectionCancelCode, "receiver tearing down"))
	}

	r.workers.Wait()
}

func (r *receiver) logCloseError(code string, err error) {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed) ||
		errors.Is(err, quic.ErrServerClosed) || errors.Is(err, quic.ErrTransportClosed) {
		return
	}

	logging.Failure(r.logger, slog.LevelWarn, "Receiver cleanup failed", "cleanup", code, err)
}

func NewReceiver(
	lifetime context.Context,
	id metadata.PeerId,
	transport *quic.Transport,
	receive transfer.ReceiveFunc,
	checkPeerTrust PeerTrustCheckFunc,
	listenerFailed func(error),
	trustChanged func(metadata.PeerId),
	logger *slog.Logger,
) Receiver {
	return &receiver{
		logger: logging.Component(logger, "receiver"),
		id:     id,
		listen: func(tlsConfig *tls.Config, quicConfig *quic.Config) (Listener, error) {
			listener, err := transport.Listen(tlsConfig, quicConfig)
			if err != nil {
				return nil, err
			}

			return &quicListener{listener: listener}, nil
		},
		receive:        receive,
		conns:          make(map[Conn]struct{}),
		checkPeerTrust: checkPeerTrust,
		listenerFailed: listenerFailed,
		trustChanged:   trustChanged,
		lifetime:       lifetime,
	}
}
