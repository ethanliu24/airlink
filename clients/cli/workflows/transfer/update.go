package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"

	tea "charm.land/bubbletea/v2"
)

type FocusTarget int

const (
	KeepFocus FocusTarget = iota
	FocusPage
	FocusCommand
)

type UpdateResult struct {
	Command tea.Cmd
	Focus   FocusTarget
	Err     error
}

func (c *Model) Update(page *PageState, msg tea.Msg) (UpdateResult, bool) {
	switch msg := msg.(type) {
	case *commands.TransferSendMsg:
		if msg != nil {
			return c.startSendWorkflow(page, *msg), true
		}
	case FileSelectedMsg:
		return c.handleFileSelected(page, msg), true
	case components.FilePickerLoadedMsg:
		return UpdateResult{Command: page.UpdateInput(msg)}, true
	case components.FilePickerSelectedMsg:
		if page.FilePicker != nil && page.FilePicker == msg.Picker {
			return c.handleFileSelected(page, FileSelectedMsg{WorkflowId: page.WorkflowId, Path: msg.Path}), true
		}
	case PeerSelectedMsg:
		return c.handlePeerSelected(page, msg), true
	case PeerDiscoveryRefreshMsg:
		if page.PeerDiscovery != nil && page.PeerDiscovery == msg.Picker {
			return UpdateResult{Command: c.refreshPeerDiscovery(page.PeerDiscovery)}, true
		}
	case components.DiscoveredPeerSelectedMsg:
		if page.PeerDiscovery != nil && page.PeerDiscovery == msg.Picker {
			return c.handlePeerSelected(page, PeerSelectedMsg{WorkflowId: page.WorkflowId, PeerID: msg.PeerID, PeerAddr: msg.PeerAddr}), true
		}
	case SendResultMsg:
		return c.handleSendResult(page, msg), true
	case SendCancelResultMsg:
		return c.handleSendCancelResult(page, msg), true
	default:
		return UpdateResult{}, false
	}
	return UpdateResult{}, true
}

func (c *Model) HandleKey(page *PageState, msg tea.KeyPressMsg) UpdateResult {
	if picker := page.FilePicker; picker != nil {
		if msg.Keystroke() == "esc" && !picker.EditingPath() {
			return UpdateResult{Focus: FocusCommand}
		}
		return UpdateResult{Command: picker.Update(msg)}
	}
	if picker := page.PeerDiscovery; picker != nil {
		switch msg.Keystroke() {
		case "backspace":
			return c.backToFilePicker(page)
		case "esc":
			return UpdateResult{Focus: FocusCommand}
		}
		return UpdateResult{Command: picker.Update(msg)}
	}
	if msg.Keystroke() == "esc" {
		return UpdateResult{Focus: FocusCommand}
	}
	return UpdateResult{}
}

func (page *PageState) UpdateInput(msg tea.Msg) tea.Cmd {
	if picker := page.FilePicker; picker != nil {
		return picker.Update(msg)
	}
	return nil
}

func (page *PageState) Blur() {
	if picker := page.FilePicker; picker != nil {
		picker.Blur()
	}
}
