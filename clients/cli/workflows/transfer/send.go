package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/workflows"
	"airlink/internal/node"
	"airlink/internal/transfer"
	"fmt"
	"net"
	"os"

	"github.com/google/uuid"
)

type SendResultMsg struct {
	WorkflowId workflows.WorkflowId
	ID         transfer.TransferId
	Err        error
}

type SendWorkflowStatus string

const (
	SendDraft    SendWorkflowStatus = "draft"
	SendStarting SendWorkflowStatus = "starting"
	SendSending  SendWorkflowStatus = "sending"
	SendFailed   SendWorkflowStatus = "failed"
)

type SendWorkflow struct {
	ID         workflows.WorkflowId
	Request    commands.TransferSendMsg
	Status     SendWorkflowStatus
	Missing    MissingSendField
	TransferID transfer.TransferId
	Err        error
}

// MissingSendField identifies the next input needed before a send can begin.
type MissingSendField string

const (
	MissingFilePath MissingSendField = "file path"
	MissingPeerID   MissingSendField = "peer ID"
	MissingPeerAddr MissingSendField = "peer address"
)

func (f MissingSendField) Error() string {
	return string(f) + " is required"
}

// NextMissingSendField returns the next required input, or an empty value when
// the request is complete.
func NextMissingSendField(msg commands.TransferSendMsg) MissingSendField {
	if msg.AbsPath == "" {
		return MissingFilePath
	}

	if msg.PeerId == "" {
		return MissingPeerID
	}

	if msg.PeerAddr == "" {
		return MissingPeerAddr
	}

	return ""
}

func Send(n *node.P2PNode, msg commands.TransferSendMsg) (transfer.TransferId, error) {
	if missing := NextMissingSendField(msg); missing != "" {
		return "", missing
	}

	info, err := os.Stat(msg.AbsPath)
	if err != nil {
		return "", fmt.Errorf("stat source file: %w", err)
	}

	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("path is not a regular file: %s", msg.AbsPath)
	}

	if err := uuid.Validate(msg.PeerId); err != nil {
		return "", fmt.Errorf("invalid peer ID: %w", err)
	}

	addr, err := net.ResolveUDPAddr("udp", msg.PeerAddr)
	if err != nil {
		return "", fmt.Errorf("invalid peer address: %w", err)
	}

	if addr.IP == nil || addr.IP.IsUnspecified() || addr.Port == 0 {
		return "", fmt.Errorf("peer address must specify a host and nonzero port")
	}

	return n.SendFile(msg.PeerId, addr, msg.AbsPath)
}
