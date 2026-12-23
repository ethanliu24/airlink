package pages

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/workflows"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/metadata"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/key"
	"github.com/charmbracelet/x/ansi"
)

const (
	peerDiscoveryTitleGap          = 1
	peerDiscoveryMinTitleGapHeight = 12
)

type TransfersState struct {
	WorkflowId    workflows.WorkflowId
	Missing       transfer.MissingSendField // Displayed step; may be file selection during reselecting.
	SelectedFile  string
	FilePicker    *components.FilePicker
	PeerDiscovery *components.PeerDiscovery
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
	cancel := key.NewBinding(key.WithKeys("ctrl+x"), key.WithHelp("ctrl+x", "cancel"))
	switch state.Missing {
	case transfer.MissingFilePath:
		if state.FilePicker != nil && height > 1 {
			return "Send / Choose a file\n" + state.FilePicker.View(width, height-1, cancel)
		}
		return "Send / Choose a file"
	case transfer.MissingPeerID, transfer.MissingPeerAddr:
		title := "Send / Choose a recipient"
		remaining := height - 1
		if state.SelectedFile != "" && remaining > 0 {
			file := "File: " + components.SafeTerminalText(filepath.Base(state.SelectedFile))
			title += "\n" + ansi.Truncate(file, width, "...")
			remaining--
		}
		if state.PeerDiscovery != nil && remaining > 0 {
			gap := 0
			if height >= peerDiscoveryMinTitleGapHeight {
				gap = min(peerDiscoveryTitleGap, remaining-1)
			}
			back := key.NewBinding(key.WithKeys("backspace"), key.WithHelp("backspace", "back"))
			return title + strings.Repeat("\n", 1+gap) + state.PeerDiscovery.View(width, remaining-gap, back, cancel)
		}
		return title
	default:
		if state.WorkflowId != "" {
			return viewCancelableSend(state, width, height, cancel)
		}
		return "Transfers"
	}
}

func viewCancelableSend(state *TransfersState, width, height int, cancel key.Binding) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	lines := []string{"Transfers"}
	if state.SelectedFile != "" && height > 1 {
		lines = append(lines, ansi.Truncate("File: "+components.SafeTerminalText(filepath.Base(state.SelectedFile)), width, "..."))
	}
	if len(lines) < height {
		for len(lines) < height-1 {
			lines = append(lines, "")
		}
		lines = append(lines, components.ViewHelp(width, cancel, key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "command"))))
	}
	return strings.Join(lines, "\n")
}
