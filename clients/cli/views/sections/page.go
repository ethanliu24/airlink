package sections

import (
	"airlink/clients/cli/views/pages/home"
	"airlink/clients/cli/views/pages/transfers"
	"airlink/clients/cli/workflows/transfer"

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
	Transfers transfer.PageState
}

var pageTabs = []struct {
	id    Tab
	title string
	view  func(*PageState, int, int) string
}{
	{HomeTab, "Home", func(_ *PageState, _, _ int) string {
		return home.ViewHome()
	}},
	{TransfersTab, "Transfers", func(state *PageState, width, height int) string {
		return transfers.ViewTransfers(&state.Transfers, width, height)
	}},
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

func ViewPage(state *PageState, width, height int) string {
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
				content = tab.view(state, max(0, width-2*contentPaddingX), max(0, height-1-2*contentPaddingY))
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
