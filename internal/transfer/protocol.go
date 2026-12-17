package transfer

import (
	"airlink/internal/event"
	"airlink/internal/security"
	"io"
	"time"

	"github.com/google/uuid"
)

const (
	transferAcceptTimeoutDuration = 5 * time.Minute
	senderName                    = "Bob"     // TODO handle this more properly
	clientName                    = "airlink" // TODO handle this more properly
	clientVersion                 = "0.0.1"   // TODO handle this more properly
)

type TransferId = string

type TransferStream interface {
	io.ReadWriteCloser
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

type SendFunc func(TransferStream, string) (TransferId, error)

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

func emitTimeoutEvent(emitCb event.EmitEventFunc, transferId TransferId, message string) error {
	payload := &TransferTimedOutPayload{TransferId: transferId, Message: message}
	event, err := event.NewEvent(TransferTimedOutEvtName, payload)
	if err != nil {
		return err
	}

	err = emitCb(event)
	if err != nil {
		return err
	}

	return nil
}
