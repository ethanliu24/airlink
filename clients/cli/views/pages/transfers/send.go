package transfers

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/workflows/transfer"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/key"
	"github.com/charmbracelet/x/ansi"
)

const (
	peerDiscoveryTitleGap          = 1
	peerDiscoveryMinTitleGapHeight = 12
)

func viewSend(state *transfer.PageState, width, height int) string {
	cancel := key.NewBinding(key.WithKeys("ctrl+x"), key.WithHelp("ctrl+x", "cancel"))
	if state.FilePicker != nil || state.Missing == transfer.MissingFilePath {
		if state.FilePicker != nil && height > 1 {
			return "Send / Choose a file\n" + state.FilePicker.View(width, height-1, cancel)
		}
		return "Send / Choose a file"
	}
	switch state.Missing {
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
		return viewCancelableSend(state, width, height, cancel)
	}
}

func viewCancelableSend(state *transfer.PageState, width, height int, cancel key.Binding) string {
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
