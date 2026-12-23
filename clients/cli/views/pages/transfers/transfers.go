package transfers

import "airlink/clients/cli/workflows/transfer"

func ViewTransfers(state *transfer.PageState, width, height int) string {
	switch state.Missing {
	case transfer.MissingFilePath, transfer.MissingPeerID, transfer.MissingPeerAddr:
		return viewSend(state, width, height)
	default:
		if state.WorkflowId != "" {
			return viewSend(state, width, height)
		}
		return "Transfers"
	}
}
