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

	"github.com/google/uuid"
	"github.com/quic-go/quic-go"
)

var ErrUnexpectedPeerID = errors.New("unexpected peer ID")

type Sender interface {
	Send(expectedPeerID metadata.PeerId, addr *net.UDPAddr, filename string, tlsConfig *tls.Config, quicConfig *quic.Config) (metadata.TransferId, error)
	CleanUp()
}

type dialFunc func(context.Context, net.Addr, *tls.Config, *quic.Config) (Conn, error)

type sender struct {
	logger         *slog.Logger
	id             metadata.PeerId
	dial           dialFunc
	send           transfer.SendFunc
	checkPeerTrust PeerTrustCheckFunc

	ctx      context.Context
	cancel   context.CancelFunc
	stopOnce sync.Once
	mu       sync.Mutex
	conns    map[Conn]struct{}
}

func (s *sender) authenticate(ctx context.Context, conn Conn) (*security.PeerIdentity, error) {
	authStream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, fmt.Errorf("open authentication stream: %w", err)
	}

	defer authStream.Close()

	if deadline, ok := ctx.Deadline(); ok {
		if err := authStream.SetDeadline(deadline); err != nil {
			return nil, fmt.Errorf("set authentication deadline: %w", err)
		}
	}

	peer, err := exchangePeerIdentity(authStream, s.id, conn.ConnectionState())
	if err != nil {
		return nil, fmt.Errorf("exchange peer identity: %w", err)
	}

	return peer, nil
}

func (s *sender) track(conn Conn) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.ctx.Err(); err != nil {
		return err
	}

	s.conns[conn] = struct{}{}

	return nil
}

func (s *sender) forget(conn Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, tracked := s.conns[conn]
	delete(s.conns, conn)

	return tracked
}

func (s *sender) closeCompletedConnection(conn Conn, transferErr error) {
	if !s.forget(conn) {
		return
	}

	code := quic.ApplicationErrorCode(0)
	if errors.Is(transferErr, context.Canceled) {
		code = ConnectionCancelCode
	}

	if err := conn.CloseWithError(code, "send transfer finished"); err != nil {
		logging.Failure(
			s.logger,
			slog.LevelWarn,
			"Could not close sender connection",
			"cleanup",
			"connection_close_failed",
			err,
		)
	}
}

func (s *sender) Send(
	expectedPeerID metadata.PeerId,
	receiverAddr *net.UDPAddr,
	filename string,
	tlsConfig *tls.Config,
	quicConfig *quic.Config,
) (metadata.TransferId, error) {
	if err := s.ctx.Err(); err != nil {
		return "", fmt.Errorf("sender closed: %w", err)
	}
	return s.send(s.ctx, transfer.SendRequest{PeerId: expectedPeerID, PeerAddr: receiverAddr, FilePath: filename}, func(ctx context.Context, request transfer.SendRequest) (transfer.TransferStream, func(error), error) {
		return s.openStream(ctx, request.PeerId, request.PeerAddr, tlsConfig, quicConfig)
	})
}

func (s *sender) openStream(
	setupCtx context.Context,
	expectedPeerID metadata.PeerId,
	receiverAddr *net.UDPAddr,
	tlsConfig *tls.Config,
	quicConfig *quic.Config,
) (transfer.TransferStream, func(error), error) {
	if err := s.ctx.Err(); err != nil {
		return nil, nil, fmt.Errorf("sender closed: %w", err)
	}
	if err := setupCtx.Err(); err != nil {
		return nil, nil, err
	}

	expectedID, err := uuid.Parse(expectedPeerID)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid expected peer ID %q: %w", expectedPeerID, err)
	}

	ctx, cancel := context.WithTimeout(setupCtx, metadata.MaxHandshakeTimeoutSeconds)
	defer cancel()

	conn, err := s.dial(ctx, receiverAddr, tlsConfig, quicConfig)
	if err != nil {
		return nil, nil, fmt.Errorf("dial peer: %w", err)
	}

	if err := s.track(conn); err != nil {
		_ = conn.CloseWithError(ConnectionCancelCode, "sender shutting down")
		return nil, nil, fmt.Errorf("sender closed: %w", err)
	}

	closeReason := "peer identity exchange failed"
	defer func() {
		if closeReason != "" && s.forget(conn) {
			_ = conn.CloseWithError(0, closeReason)
		}
	}()

	peer, err := s.authenticate(ctx, conn)
	if err != nil {
		return nil, nil, err
	}

	if peer.PeerID() != expectedID.String() {
		closeReason = "unexpected peer ID"
		return nil, nil, fmt.Errorf("%w: expected %q, received %q", ErrUnexpectedPeerID, expectedID, peer.PeerID())
	}

	if err := s.checkPeerTrust(peer); err != nil {
		closeReason = "peer trust check failed"
		return nil, nil, fmt.Errorf("send to peer %q: %w", peer.PeerID(), err)
	}

	closeReason = "send setup failed"

	stream, err := conn.OpenStream()
	if err != nil {
		return nil, nil, fmt.Errorf("open data stream: %w", err)
	}

	closeReason = ""
	context.AfterFunc(conn.Context(), func() { s.forget(conn) })

	return stream, func(transferErr error) { s.closeCompletedConnection(conn, transferErr) }, nil
}

func (s *sender) CleanUp() {
	s.stopOnce.Do(func() {
		s.cancel()

		s.mu.Lock()
		conns := s.conns
		s.conns = nil
		s.mu.Unlock()

		for conn := range conns {
			err := conn.CloseWithError(ConnectionCancelCode, "sender shutting down")
			if err != nil {
				logging.Failure(s.logger, slog.LevelWarn, "Could not close sender connection",
					"cleanup", "connection_close_failed", err)
			}
		}
	})
}

func NewSender(
	id metadata.PeerId,
	transport *quic.Transport,
	send transfer.SendFunc,
	checkPeerTrust PeerTrustCheckFunc,
	logger *slog.Logger,
) Sender {
	ctx, cancel := context.WithCancel(context.Background())

	return &sender{
		logger: logging.Component(logger, "sender").With("direction", "send"),
		id:     id,
		dial: func(ctx context.Context, addr net.Addr, tlsConf *tls.Config, conf *quic.Config) (Conn, error) {
			conn, err := transport.Dial(ctx, addr, tlsConf, conf)
			if err != nil {
				return nil, err
			}

			return &quicConn{
				conn: conn,
			}, nil
		},
		ctx:            ctx,
		cancel:         cancel,
		conns:          make(map[Conn]struct{}),
		send:           send,
		checkPeerTrust: checkPeerTrust,
	}
}
