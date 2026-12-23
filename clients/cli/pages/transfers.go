package pages

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/workflows"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/metadata"
)

type TransfersState struct {
	WorkflowId workflows.WorkflowId
	Missing    transfer.MissingSendField
	FilePicker *components.FilePicker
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

func ViewTransfers(state *TransfersState, width, height int) string {
	switch state.Missing {
	case transfer.MissingFilePath:
		if state.FilePicker != nil && height > 1 {
			return "Send / Choose a file\n" + state.FilePicker.View(width, height-1)
		}
		return "Send / Choose a file"
	case transfer.MissingPeerID, transfer.MissingPeerAddr:
		return "Send / Choose a recipient"
	default:
		return "Transfers"
	}
}
