package node

import (
	"airlink/internal/file"
	"airlink/internal/transfer"
	"net"
)

func (n *P2PNode) SendFile(expectedPeerID NodeId, receiverAddr *net.UDPAddr, filename string) (transfer.TransferId, error) {
	n.lifecycleMu.Lock()
	if n.closing {
		n.lifecycleMu.Unlock()
		return "", ErrNodeClosed
	}

	if !n.started {
		n.lifecycleMu.Unlock()
		return "", ErrNodeNotStarted
	}

	n.workers.Add(1)
	n.lifecycleMu.Unlock()
	defer n.workers.Done()

	return n.sender.Send(expectedPeerID, receiverAddr, filename, n.clientTLS, n.quicConfig)
}

func (n *P2PNode) listen() error {
	return n.receiver.Listen(n.serverTLS, n.quicConfig)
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

func (n *P2PNode) CancelReceive(id transfer.TransferId) error {
	return n.transferManager.CancelReceive(id)
}

func (n *P2PNode) CancelSend(id transfer.TransferId) error {
	return n.transferManager.CancelSend(id)
}
