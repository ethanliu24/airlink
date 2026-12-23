package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/pages"
	"airlink/clients/cli/sections"
	"airlink/clients/cli/workflows/transfer"

	"charm.land/bubbletea/v2"
)

func globalKeybinding(m *Model, key string) (tea.Cmd, bool) {
	switch key {
	case "ctrl+c":
		return tea.Quit, true
	case "ctrl+x":
		if m.focusedSection == pageSection && m.pageSecState.ActiveTab == sections.TransfersTab && m.hasTransferPage() {
			return m.cancelFocusedSend(), true
		}
	case "f2":
		return m.focusCommand(), true
	case "f3":
		if m.pageSecState.ActiveTab == sections.TransfersTab && m.hasTransferPage() {
			m.focusTransferPage()
			return nil, true
		}
	case "alt+super+left", "ctrl+pgup", "f7":
		m.pageSecState.MoveTab(-1)
		return m.focusCurrentTab(), true
	case "alt+super+right", "ctrl+pgdown", "f9":
		m.pageSecState.MoveTab(1)
		return m.focusCurrentTab(), true
	}

	return nil, false
}

func (m *Model) handleKeyPressMsg(msg tea.KeyPressMsg) tea.Cmd {
	if cmd, handled := globalKeybinding(m, msg.Keystroke()); handled {
		return cmd
	}

	switch m.focusedSection {
	case commandSection:
		return sections.CommandSectionKeybinding(m.commandSecState, msg)
	case pageSection:
		if picker := m.pageSecState.Transfers.FilePicker; picker != nil && m.pageSecState.ActiveTab == sections.TransfersTab {
			if msg.Keystroke() == "esc" && !picker.EditingPath() {
				return m.focusCommand()
			}
			return picker.Update(msg)
		}
		if picker := m.pageSecState.Transfers.PeerDiscovery; picker != nil && m.pageSecState.ActiveTab == sections.TransfersTab {
			switch msg.Keystroke() {
			case "backspace":
				return m.backToFilePicker()
			case "esc":
				return m.focusCommand()
			}
			return picker.Update(msg)
		}
		if m.pageSecState.ActiveTab == sections.TransfersTab && msg.Keystroke() == "esc" {
			return m.focusCommand()
		}
	}

	return nil
}

func (m *Model) focusCommand() tea.Cmd {
	if m.focusedSection == commandSection {
		return nil
	}
	if picker := m.pageSecState.Transfers.FilePicker; picker != nil {
		picker.Blur()
	}
	m.focusedSection = commandSection
	return m.commandSecState.Input.Focus()
}

func (m *Model) focusTransferPage() {
	m.commandSecState.Input.Blur()
	m.focusedSection = pageSection
}

func (m *Model) hasTransferPage() bool {
	page := m.pageSecState.Transfers
	return page.WorkflowId != ""
}

func (m *Model) focusCurrentTab() tea.Cmd {
	if m.pageSecState.ActiveTab == sections.TransfersTab && m.hasTransferPage() {
		m.focusTransferPage()
	} else if m.focusedSection == pageSection && m.hasTransferPage() {
		return m.focusCommand()
	}
	return nil
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if cmd := m.handleKeyPressMsg(msg); cmd != nil {
			return m, cmd
		}
	case *commands.TransferSendMsg:
		if msg != nil {
			return m, m.startSendWorkflow(*msg)
		}
	case pages.FileSelectedMsg:
		return m, m.handleFileSelected(msg)
	case components.FilePickerLoadedMsg:
		if picker := m.pageSecState.Transfers.FilePicker; picker != nil {
			return m, picker.Update(msg)
		}
	case components.FilePickerSelectedMsg:
		page := m.pageSecState.Transfers
		if page.FilePicker != nil && page.FilePicker == msg.Picker {
			return m, m.handleFileSelected(pages.FileSelectedMsg{WorkflowId: page.WorkflowId, Path: msg.Path})
		}
	case pages.PeerSelectedMsg:
		return m, m.handlePeerSelected(msg)
	case peerDiscoveryRefreshMsg:
		if picker := m.pageSecState.Transfers.PeerDiscovery; picker != nil && picker == msg.picker {
			return m, m.refreshPeerDiscovery(picker)
		}
	case components.DiscoveredPeerSelectedMsg:
		page := m.pageSecState.Transfers
		if page.PeerDiscovery != nil && page.PeerDiscovery == msg.Picker {
			return m, m.handlePeerSelected(pages.PeerSelectedMsg{WorkflowId: page.WorkflowId, PeerID: msg.PeerID, PeerAddr: msg.PeerAddr})
		}
	case transfer.SendResultMsg:
		return m, m.handleSendResult(msg)
	case sendCancelResultMsg:
		m.handleSendCancelResult(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	default:
		if m.focusedSection == commandSection {
			return m, m.commandSecState.Input.Update(msg)
		}
		if m.focusedSection == pageSection && m.pageSecState.ActiveTab == sections.TransfersTab {
			if picker := m.pageSecState.Transfers.FilePicker; picker != nil {
				return m, picker.Update(msg)
			}
		}
	}

	return m, nil
}
