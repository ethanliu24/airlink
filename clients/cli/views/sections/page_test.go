package sections

import (
	"airlink/clients/cli/views/pages/home"
	"airlink/clients/cli/workflows/transfer"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestViewPageTabs(t *testing.T) {
	tests := []struct {
		name string
		tab  Tab
		want string
	}{
		{"default", "", "[ Home ] Transfers Peers Settings Help"},
		{"home", HomeTab, "[ Home ] Transfers Peers Settings Help"},
		{"transfers", TransfersTab, "Home [ Transfers ] Peers Settings Help"},
		{"peers", PeersTab, "Home Transfers [ Peers ] Settings Help"},
		{"settings", SettingsTab, "Home Transfers Peers [ Settings ] Help"},
		{"help", HelpTab, "Home Transfers Peers Settings [ Help ]"},
		{"unknown", Tab("unknown"), "Home Transfers Peers Settings Help"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := &PageState{ActiveTab: tt.tab}
			header, _, _ := strings.Cut(ansi.Strip(ViewPage(state, 58, 15)), "\n")
			if got := strings.Join(strings.Fields(header), " "); got != tt.want {
				t.Errorf("tab header = %q, want %q", got, tt.want)
			}
			if state.ActiveTab != tt.tab {
				t.Errorf("rendering changed active tab to %q", state.ActiveTab)
			}
		})
	}
}

func TestViewPageContent(t *testing.T) {
	for _, tab := range []Tab{"", HomeTab, TransfersTab, PeersTab, SettingsTab, HelpTab} {
		t.Run(string(tab), func(t *testing.T) {
			_, content, _ := strings.Cut(ansi.Strip(ViewPage(&PageState{ActiveTab: tab}, 58, 15)), "\n")
			want := ""
			if tab == "" || tab == HomeTab {
				want = ansi.Strip(home.ViewHome())
			} else if tab == TransfersTab {
				want = "Transfers"
			}
			if got := strings.TrimSpace(content); got != want {
				t.Errorf("page content = %q, want %q", got, want)
			}
		})
	}
}

func TestViewPageSwitchesContent(t *testing.T) {
	state := &PageState{ActiveTab: HomeTab}
	home := ViewPage(state, 58, 15)

	state.ActiveTab = PeersTab
	peers := ViewPage(state, 58, 15)
	if home == peers {
		t.Fatal("switching tabs did not change the page")
	}

	state.ActiveTab = HomeTab
	if got := ViewPage(state, 58, 15); got != home {
		t.Error("returning to Home did not restore its view")
	}
}

func TestViewPageContentPadding(t *testing.T) {
	lines := strings.Split(ansi.Strip(ViewPage(&PageState{ActiveTab: HomeTab}, 58, 15)), "\n")
	if len(lines) != 4 {
		t.Fatalf("rendered page has %d lines, want tab row, content and two padding rows", len(lines))
	}
	if strings.TrimSpace(lines[1]) != "" || strings.TrimSpace(lines[3]) != "" {
		t.Error("page content is missing vertical padding")
	}
	if !strings.HasPrefix(lines[2], "  Home") {
		t.Errorf("page content line = %q, want Home with two spaces of left padding", lines[2])
	}
}

func TestPageStateMoveTab(t *testing.T) {
	tests := []struct {
		name   string
		start  Tab
		offset int
		want   Tab
	}{
		{"default next", "", 1, TransfersTab},
		{"default previous", "", -1, HelpTab},
		{"next", TransfersTab, 1, PeersTab},
		{"previous", SettingsTab, -1, PeersTab},
		{"wrap forward", HelpTab, 1, HomeTab},
		{"wrap backward", HomeTab, -1, HelpTab},
		{"multiple forward", HomeTab, 7, PeersTab},
		{"multiple backward", HomeTab, -7, SettingsTab},
		{"no movement", PeersTab, 0, PeersTab},
		{"unknown tab", Tab("unknown"), 1, TransfersTab},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := &PageState{ActiveTab: tt.start}
			state.MoveTab(tt.offset)
			if state.ActiveTab != tt.want {
				t.Errorf("active tab = %q, want %q", state.ActiveTab, tt.want)
			}
		})
	}
}

func TestPageTabNavigationPreservesTransferStep(t *testing.T) {
	state := &PageState{
		ActiveTab: TransfersTab,
		Transfers: transfer.PageState{
			TransferId: "pending-send",
			Missing:    transfer.MissingFilePath,
		},
	}
	want := state.Transfers
	state.MoveTab(1)
	if state.ActiveTab != PeersTab || strings.Contains(ViewPage(state, 58, 15), "Choose a file") {
		t.Fatal("switching away did not open the peers tab")
	}
	state.MoveTab(-1)
	if state.ActiveTab != TransfersTab || state.Transfers != want || !strings.Contains(ViewPage(state, 58, 15), "Choose a file") {
		t.Fatal("returning to Transfers did not restore the pending send step")
	}
}
