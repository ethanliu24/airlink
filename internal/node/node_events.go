package node

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/transfer"
)

// For node level events
func (n *P2PNode) nodeEventHandler() event.EventHandlerFunc {
	return func(e event.Event) error {
		return nil
	}
}

// For app level events
func (n *P2PNode) RegisterEventHandler(handler event.EventHandlerFunc) error {
	return n.appEventManager.RegisterEventHandler(handler)
}

func (n *P2PNode) SubmitTransferAcceptDecision(id transfer.TransferId, decision transfer.TransferAcceptDecision) error {
	return n.transferManager.SubmitTransferAcceptDecision(id, decision)
}

func (n *P2PNode) SubmitDownloadDestination(id transfer.TransferId, destination string) error {
	return n.transferManager.SubmitDownloadDestination(id, destination)
}

func (n *P2PNode) SubmitDuplicatedDestinationHandling(id transfer.TransferId, mode file.WriterCommitMode) error {
	return n.transferManager.SubmitDuplicatedDestinationHandling(id, mode)
}
