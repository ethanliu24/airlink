package sections

import (
	"airlink/clients/cli/pages"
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
			header, _, _ := strings.Cut(ansi.Strip(ViewPage(state)), "\n")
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
			_, content, _ := strings.Cut(ansi.Strip(ViewPage(&PageState{ActiveTab: tab})), "\n")
			want := ""
			if tab == "" || tab == HomeTab {
				want = ansi.Strip(pages.ViewHome())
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
	home := ViewPage(state)

	state.ActiveTab = PeersTab
	peers := ViewPage(state)
	if home == peers {
		t.Fatal("switching tabs did not change the page")
	}

	state.ActiveTab = HomeTab
	if got := ViewPage(state); got != home {
		t.Error("returning to Home did not restore its view")
	}
}

func TestViewPageContentPadding(t *testing.T) {
	lines := strings.Split(ansi.Strip(ViewPage(&PageState{ActiveTab: HomeTab})), "\n")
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
