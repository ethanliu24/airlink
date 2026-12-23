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

var pageTabs = []struct {
	id    Tab
	title string
	view  func(*PageState) string
}{
	{HomeTab, "Home", func(_ *PageState) string { return pages.ViewHome() }},
	{TransfersTab, "Transfers", func(state *PageState) string { return pages.ViewTransfers(&state.Transfers) }},
	{PeersTab, "Peers", nil},
	{SettingsTab, "Settings", nil},
	{HelpTab, "Help", nil},
}

func (state *PageState) MoveTab(offset int) {
	index := 0
	for i, tab := range pageTabs {
		if tab.id == state.ActiveTab {
			index = i
			break
		}
	}

	count := len(pageTabs)
	index = (index + offset%count + count) % count
	state.ActiveTab = pageTabs[index].id
}

func ViewPage(state *PageState) string {
	activeTab := state.ActiveTab
	if activeTab == "" {
		activeTab = HomeTab
	}

	tabStyle := lipgloss.NewStyle().Padding(0, 1)
	activeStyle := tabStyle.Bold(true)
	renderedTabs := make([]string, 0, len(pageTabs))
	content := ""

	for _, tab := range pageTabs {
		if tab.id == activeTab {
			renderedTabs = append(renderedTabs, activeStyle.Render("[ "+tab.title+" ]"))
			if tab.view != nil {
				content = tab.view(state)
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
