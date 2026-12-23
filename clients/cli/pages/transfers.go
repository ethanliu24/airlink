package pages

import (
	"airlink/clients/cli/workflows"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/metadata"
)

type TransfersState struct {
	WorkflowId workflows.WorkflowId
	Missing    transfer.MissingSendField
}

type FileSelectedMsg struct {
	WorkflowId workflows.WorkflowId
	Path       string
}

type PeerSelectedMsg struct {
	WorkflowId workflows.WorkflowId
	PeerID     metadata.PeerId
	PeerAddr   string
}

func ViewTransfers(state *TransfersState) string {
	switch state.Missing {
	case transfer.MissingFilePath:
		return "Send / Choose a file"
	case transfer.MissingPeerID, transfer.MissingPeerAddr:
		return "Send / Choose a recipient"
	default:
		return "Transfers"
	}
}
