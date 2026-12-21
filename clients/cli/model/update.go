package model

import (
	"airlink/clients/cli/sections"

	"charm.land/bubbletea/v2"
)

func globalKeybinding(_ *Model, key string) tea.Cmd {
	switch key {
	case "ctrl+c":
		return tea.Quit
	}

	return nil
}

func (m *Model) handleKeyPressMsg(msg tea.KeyPressMsg) tea.Cmd {
	var cmd tea.Cmd = nil
	key := msg.String()

	switch m.focusedSection {
	case commandSection:
		cmd = sections.CommandSectionKeybinding(m.commandSecState, msg)
	}

	if cmd == nil {
		cmd = globalKeybinding(m, key)
	}

	return cmd
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if cmd := m.handleKeyPressMsg(msg); cmd != nil {
			return m, cmd
		}
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	default:
		if m.focusedSection == commandSection {
			return m, m.commandSecState.Input.Update(msg)
		}
	}

	return m, nil
}
