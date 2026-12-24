package transfer

import (
	"airlink/internal/metadata"
	"airlink/internal/security"
	"context"
	"io"
	"time"

	"github.com/google/uuid"
)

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
	getId() metadata.TransferId
	setId(metadata.TransferId)
	run() TransferResult
	abortStream()
}

type ReceiveFunc func(TransferStream, *security.PeerIdentity) (metadata.TransferId, error)

type OpenSendStreamFunc func(context.Context, SendRequest) (TransferStream, func(error), error)

type SendFunc func(context.Context, SendRequest, OpenSendStreamFunc) (metadata.TransferId, error)

type CheckPeerIsTrustedFunc func(*security.PeerIdentity) (bool, error)

type TransferAcceptDecision int

const (
	TransferDecline TransferAcceptDecision = iota
	TransferAccept
	TransferAcceptAndTrust
)

type generateIdTransferFunc func() (metadata.TransferId, error)

func generateTransferId() (metadata.TransferId, error) {
	uuid, err := uuid.NewV7()
	if err != nil {
		return "", err
	}

	return uuid.String(), nil
}
