package model

import (
    tea "charm.land/bubbletea/v2"
)

func (m Model) View() tea.View {
    s := "CLI Started\n"
	s += "Lst key pressed: " + m.key
    s += "\nPress ctrl+c to quit.\n"

    view := tea.NewView(s)
	view.AltScreen = true
	return view
}
