package node

import (
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer"

	"net"
)

// SendFile starts a send. Empty IDs and filenames and a nil address are
// requested through app events; those sends are admitted before connecting.
func (n *P2PNode) SendFile(expectedPeerID NodeId, receiverAddr *net.UDPAddr, filename string) (metadata.TransferId, error) {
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

func (n *P2PNode) SubmitSendFilePath(id metadata.TransferId, path string) error {
	return n.transferManager.SubmitSendFilePath(id, path)
}

func (n *P2PNode) SubmitSendPeerAddr(id metadata.TransferId, addr *net.UDPAddr) error {
	return n.transferManager.SubmitSendPeerAddr(id, addr)
}

func (n *P2PNode) SubmitSendPeerId(id metadata.TransferId, peerId NodeId) error {
	return n.transferManager.SubmitSendPeerId(id, peerId)
}

func (n *P2PNode) SubmitSendPeer(id metadata.TransferId, peerId NodeId, addr *net.UDPAddr) error {
	return n.transferManager.SubmitSendPeer(id, peerId, addr)
}

func (n *P2PNode) UpdateSendFilePath(id metadata.TransferId, path string) error {
	return n.transferManager.UpdateSendFilePath(id, path)
}

func (n *P2PNode) listen() error {
	return n.receiver.Listen(n.serverTLS, n.quicConfig)
}

func (n *P2PNode) SubmitTransferAcceptDecision(id metadata.TransferId, decision transfer.TransferAcceptDecision) error {
	return n.transferManager.SubmitTransferAcceptDecision(id, decision)
}

func (n *P2PNode) SubmitDownloadDestination(id metadata.TransferId, destination string) error {
	return n.transferManager.SubmitDownloadDestination(id, destination)
}

func (n *P2PNode) SubmitDuplicatedDestinationHandling(id metadata.TransferId, mode file.WriterCommitMode) error {
	return n.transferManager.SubmitDuplicatedDestinationHandling(id, mode)
}

func (n *P2PNode) CancelReceive(id metadata.TransferId) error {
	return n.transferManager.CancelReceive(id)
}

func (n *P2PNode) CancelSend(id metadata.TransferId) error {
	return n.transferManager.CancelSend(id)
}
