package model

import (
	tea "charm.land/bubbletea/v2"
)

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
    switch msg := msg.(type) {

    case tea.KeyPressMsg:
		key := msg.String()
        switch key {
        case "ctrl+c":
            return m, tea.Quit
		default:
			m.key = key
        }
    }

    return m, nil
}
