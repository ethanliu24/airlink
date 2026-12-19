package transfer

import (
	"airlink/internal/security"
	"context"
	"io"
	"time"

	"github.com/google/uuid"
)

type TransferId = string

type TransferStream interface {
	io.ReadWriteCloser
	Context() context.Context
	Abort()
	SetDeadline(time.Time) error
}

type TransferResult interface {
	isTransferResult()
}

type transfer interface {
	getId() TransferId
	setId(TransferId)
	run() TransferResult
	abortStream()
}

type ReceiveFunc func(TransferStream, *security.PeerIdentity) (TransferId, error)

type SendFunc func(ctx context.Context, stream TransferStream, filename string, onComplete func(error)) (TransferId, error)

type CheckPeerIsTrustedFunc func(*security.PeerIdentity) (bool, error)

type TransferAcceptDecision int

const (
	TransferDecline TransferAcceptDecision = iota
	TransferAccept
	TransferAcceptAndTrust
)

type generateIdTransferFunc func() (TransferId, error)

func generateTransferId() (TransferId, error) {
	uuid, err := uuid.NewV7()
	if err != nil {
		return "", err
	}

	return uuid.String(), nil
}
