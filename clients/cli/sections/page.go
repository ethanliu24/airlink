package sections

import (
	"airlink/clients/cli/pages"

	"charm.land/lipgloss/v2"
)

type Tab string

const (
	HomeTab      Tab = "home"
	TransfersTab Tab = "transfers"
	PeersTab     Tab = "peers"
	SettingsTab  Tab = "settings"
	HelpTab      Tab = "help"
)

const (
	contentPaddingX = 2
	contentPaddingY = 1
)

type PageState struct {
	ActiveTab Tab
	Transfers pages.TransfersState
}

func ViewPage(state *PageState) string {
	activeTab := state.ActiveTab
	if activeTab == "" {
		activeTab = HomeTab
	}

	tabStyle := lipgloss.NewStyle().Padding(0, 1)
	activeStyle := tabStyle.Bold(true)
	tabs := []struct {
		id      Tab
		title   string
		content func() string
	}{
		{HomeTab, "Home", pages.ViewHome},
		{TransfersTab, "Transfers", func() string { return pages.ViewTransfers(&state.Transfers) }},
		{PeersTab, "Peers", nil},
		{SettingsTab, "Settings", nil},
		{HelpTab, "Help", nil},
	}
	renderedTabs := make([]string, 0, len(tabs))
	content := ""

	for _, tab := range tabs {
		if tab.id == activeTab {
			renderedTabs = append(renderedTabs, activeStyle.Render("[ "+tab.title+" ]"))
			if tab.content != nil {
				content = tab.content()
			}
		} else {
			renderedTabs = append(renderedTabs, tabStyle.Render(tab.title))
		}
	}

	contentStyle := lipgloss.NewStyle().Padding(contentPaddingY, contentPaddingX)

	return lipgloss.JoinVertical(
		lipgloss.Top,
		lipgloss.JoinHorizontal(lipgloss.Top, renderedTabs...),
		contentStyle.Render(content),
	)
}
