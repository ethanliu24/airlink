package components

import (
	"testing"

	"charm.land/bubbles/v2/key"
	"github.com/charmbracelet/x/ansi"
)

func TestViewHelp(t *testing.T) {
	pick := key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑↓", "pick"))
	send := key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "send"))
	disabled := key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back"), key.WithDisabled())

	tests := []struct {
		name     string
		width    int
		bindings []key.Binding
		want     string
	}{
		{"multiple bindings", 40, []key.Binding{pick, send}, "↑↓ pick • enter send"},
		{"disabled binding", 40, []key.Binding{pick, disabled, send}, "↑↓ pick • enter send"},
		{"only disabled", 40, []key.Binding{disabled}, ""},
		{"empty bindings", 40, nil, ""},
		{"zero width", 0, []key.Binding{pick}, ""},
		{"negative width", -1, []key.Binding{pick}, ""},
		{"truncated", 13, []key.Binding{pick, send}, "↑↓ pick …"},
		{"exact fit", 7, []key.Binding{pick}, "↑↓ pick"},
		{"no room", 1, []key.Binding{pick}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			view := ViewHelp(tt.width, tt.bindings...)
			if got := ansi.Strip(view); got != tt.want {
				t.Errorf("help = %q, want %q", got, tt.want)
			}
			if tt.width > 0 && ansi.StringWidth(view) > tt.width {
				t.Errorf("help exceeds available width %d", tt.width)
			}
		})
	}
}
