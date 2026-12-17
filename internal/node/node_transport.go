package node

import (
	"airlink/internal/transfer"
	"net"
)

func (n *P2PNode) SendFile(expectedPeerID NodeId, receiverAddr *net.UDPAddr, filename string) (transfer.TransferId, error) {
	return n.sender.Send(expectedPeerID, receiverAddr, filename, n.clientTLS, n.quicConfig)
}

func (n *P2PNode) listen() error {
	return n.receiver.Listen(n.serverTLS, n.quicConfig)
}
