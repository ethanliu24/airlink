package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/internal/metadata"

	"fmt"
	"net"
)

type SendResultMsg struct {
	start *sendStart
	ID    metadata.TransferId
	Err   error
}

// MissingSendField identifies the prompt displayed by the client.
type MissingSendField string

const (
	MissingFilePath MissingSendField = "file path"
	MissingPeerID   MissingSendField = "peer ID"
	MissingPeerAddr MissingSendField = "peer address"
)

func Send(n SendNode, msg commands.TransferSendMsg) (metadata.TransferId, error) {
	var addr *net.UDPAddr
	if msg.PeerAddr != "" {
		var err error
		addr, err = net.ResolveUDPAddr("udp", msg.PeerAddr)
		if err != nil {
			return "", fmt.Errorf("invalid peer address: %w", err)
		}
	}
	return n.SendFile(msg.PeerId, addr, msg.AbsPath)
}
