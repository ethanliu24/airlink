package transport

import (
	"airlink/internal/metadata"
	"airlink/internal/transfer"
	"context"
	"crypto/tls"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	StreamSuccess        quic.StreamErrorCode      = 0
	StreamCancelCode     quic.StreamErrorCode      = metadata.StreamCancelCode
	ConnectionCancelCode quic.ApplicationErrorCode = metadata.ConnectionCancelCode
)

type quicConn struct {
	conn *quic.Conn
}

func (c *quicConn) Context() context.Context {
	return c.conn.Context()
}

func (c *quicConn) AcceptStream(ctx context.Context) (transfer.TransferStream, error) {
	stream, err := c.conn.AcceptStream(ctx)
	if err != nil {
		return nil, err
	}

	return &quicStream{stream: stream}, nil
}

func (c *quicConn) OpenStream() (transfer.TransferStream, error) {
	stream, err := c.conn.OpenStream()
	if err != nil {
		return nil, err
	}

	return &quicStream{stream: stream}, nil
}

func (c *quicConn) CloseWithError(code quic.ApplicationErrorCode, msg string) error {
	return c.conn.CloseWithError(code, msg)
}

func (c *quicConn) OpenStreamSync(ctx context.Context) (transfer.TransferStream, error) {
	stream, err := c.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}

	return &quicStream{stream: stream}, nil
}

func (c *quicConn) ConnectionState() tls.ConnectionState {
	return c.conn.ConnectionState().TLS
}

type quicStream struct {
	stream *quic.Stream
}

func (s *quicStream) Context() context.Context {
	return s.stream.Context()
}

func (s *quicStream) Read(data []byte) (int, error) {
	return s.stream.Read(data)
}

func (s *quicStream) Write(data []byte) (int, error) {
	return s.stream.Write(data)
}

func (s *quicStream) Close() error {
	return s.stream.Close()
}

func (s *quicStream) SetDeadline(time time.Time) error {
	return s.stream.SetDeadline(time)
}

func (s *quicStream) Abort() {
	s.stream.CancelRead(StreamCancelCode)
	s.stream.CancelWrite(StreamCancelCode)
}

type quicListener struct {
	listener *quic.Listener
}

func (l *quicListener) Accept(ctx context.Context) (Conn, error) {
	conn, err := l.listener.Accept(ctx)
	if err != nil {
		return nil, err
	}

	return &quicConn{conn: conn}, nil
}

func (l *quicListener) Close() error {
	return l.listener.Close()
}
