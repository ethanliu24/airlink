package app

import (
	"airlink/clients/cli/views"

	"charm.land/bubbletea/v2"
)

func (m *Model) View() tea.View {
	layout, cursor := m.composeLayout()

	view := tea.NewView(layout)
	view.AltScreen = true
	view.Cursor = cursor
	return view
}

func (m *Model) composeLayout() (string, *tea.Cursor) {
	return views.RenderLayout(views.LayoutState{
		Width:          m.width,
		Height:         m.height,
		CommandFocused: m.focusedSection == commandSection,
		Profile:        m.profileSecState,
		Transfers:      m.transfersSecState,
		Notifications:  m.notificationsSecState,
		Page:           m.pageSecState,
		Command:        m.commandSecState,
	})
}
