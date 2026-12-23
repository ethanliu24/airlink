package app

import (
	"airlink/clients/cli/views/sections"
	"airlink/clients/cli/workflows/transfer"

	tea "charm.land/bubbletea/v2"
)

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		return m, m.handleKeyPressMsg(msg)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	}

	if result, handled := m.transferWorkflow.Update(&m.pageSecState.Transfers, msg); handled {
		return m, m.applyTransferUpdate(result)
	}
	if m.focusedSection == commandSection {
		return m, m.commandSecState.Input.Update(msg)
	}
	if m.focusedSection == pageSection && m.pageSecState.ActiveTab == sections.TransfersTab {
		return m, m.pageSecState.Transfers.UpdateInput(msg)
	}
	return m, nil
}

func (m *Model) applyTransferUpdate(result transfer.UpdateResult) tea.Cmd {
	if result.Err != nil {
		m.commandSecState.Error = result.Err.Error()
	}
	switch result.Focus {
	case transfer.FocusPage:
		m.pageSecState.ActiveTab = sections.TransfersTab
		m.focusTransferPage()
	case transfer.FocusCommand:
		return tea.Batch(result.Command, m.focusCommand())
	}
	return result.Command
}
