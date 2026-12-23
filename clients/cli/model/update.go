package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/pages"
	"airlink/clients/cli/sections"
	"airlink/clients/cli/workflows/transfer"

	"charm.land/bubbletea/v2"
)

func globalKeybinding(m *Model, key string) (tea.Cmd, bool) {
	switch key {
	case "ctrl+c":
		return tea.Quit, true
	case "alt+super+left", "ctrl+pgup", "f7":
		m.pageSecState.MoveTab(-1)
		return nil, true
	case "alt+super+right", "ctrl+pgdown", "f9":
		m.pageSecState.MoveTab(1)
		return nil, true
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
	case pages.PeerSelectedMsg:
		return m, m.handlePeerSelected(msg)
	case transfer.SendResultMsg:
		m.handleSendResult(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	default:
		if m.focusedSection == commandSection {
			return m, m.commandSecState.Input.Update(msg)
		}
	}

	return m, nil
}
