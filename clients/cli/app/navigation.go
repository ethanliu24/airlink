package app

import (
	"airlink/clients/cli/views/sections"

	"charm.land/bubbletea/v2"
)

func globalKeybinding(m *Model, key string) (tea.Cmd, bool) {
	switch key {
	case "ctrl+c":
		return tea.Quit, true
	case "ctrl+x":
		if m.focusedSection == pageSection && m.pageSecState.ActiveTab == sections.TransfersTab && m.hasTransferPage() {
			return m.applyTransferUpdate(m.transferWorkflow.CancelFocused(&m.pageSecState.Transfers)), true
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
		if m.pageSecState.ActiveTab == sections.TransfersTab {
			return m.applyTransferUpdate(m.transferWorkflow.HandleKey(&m.pageSecState.Transfers, msg))
		}
	}

	return nil
}

func (m *Model) focusCommand() tea.Cmd {
	if m.focusedSection == commandSection {
		return nil
	}
	m.pageSecState.Transfers.Blur()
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
