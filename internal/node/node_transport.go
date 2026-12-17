package node

import (
	"airlink/internal/transfer"
	"net"
)

func (n *P2PNode) SendFile(expectedPeerID NodeId, receiverAddr *net.UDPAddr, filename string) (transfer.TransferId, error) {
	n.lifecycleMu.Lock()
	if n.closing {
		n.lifecycleMu.Unlock()
		return "", ErrNodeClosed
	}

	n.workers.Add(1)
	n.lifecycleMu.Unlock()
	defer n.workers.Done()

	return n.sender.Send(expectedPeerID, receiverAddr, filename, n.clientTLS, n.quicConfig)
}

func (n *P2PNode) listen() error {
	return n.receiver.Listen(n.serverTLS, n.quicConfig)
}
