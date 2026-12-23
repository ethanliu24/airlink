package sections

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestCommandSectionKeybinding(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    *commands.TransferSendMsg
		wantErr string
	}{
		{name: "blank", input: "  "},
		{name: "invalid command", input: "unknown", wantErr: "invalid command: unknown"},
		{name: "invalid flag", input: "transfer send --unknown", wantErr: "flag parse error:"},
		{name: "transfer send", input: "transfer send --peer-id=peer", want: &commands.TransferSendMsg{PeerId: "peer"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := &CommandState{Input: components.NewInput(&components.InputOptions{VirtualCursor: true}), Error: "previous error"}
			state.Input.Focus()
			CommandSectionKeybinding(state, tea.PasteMsg{Content: tt.input})
			if got := state.Input.Value(); got != tt.input || state.Error != "previous error" {
				t.Fatalf("editing changed input or previous error: %q, %q", got, state.Error)
			}
			cmd := CommandSectionKeybinding(state, tea.KeyPressMsg{Code: tea.KeyEnter})
			if state.Input.Value() != "" {
				t.Fatal("submission did not clear the input")
			}
			if tt.wantErr == "" && state.Error != "" || tt.wantErr != "" && !strings.HasPrefix(state.Error, tt.wantErr) {
				t.Errorf("command error = %q, want %q", state.Error, tt.wantErr)
			}
			if tt.want == nil {
				if cmd != nil {
					t.Fatal("unexpected command from submission")
				}
				return
			}
			if cmd == nil {
				t.Fatal("expected command message")
			}
			got, ok := cmd().(*commands.TransferSendMsg)
			if !ok || got == nil || *got != *tt.want {
				t.Fatalf("command message = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestCommandSectionEditingKeys(t *testing.T) {
	state := &CommandState{Input: components.NewInput(&components.InputOptions{VirtualCursor: true})}
	state.Input.Focus()
	CommandSectionKeybinding(state, tea.KeyPressMsg{Code: 'a', Text: "a"})
	CommandSectionKeybinding(state, tea.KeyPressMsg{Code: 'b', Text: "b"})
	CommandSectionKeybinding(state, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := state.Input.Value(); got != "a" {
		t.Errorf("input = %q, want a", got)
	}
}

func TestViewCommand(t *testing.T) {
	state := &CommandState{Input: components.NewInput(&components.InputOptions{})}
	state.Input.Focus()
	state.Input.Update(tea.PasteMsg{Content: "abc"})
	view, cursor := ViewCommand(state, 18, 3)
	if !strings.HasPrefix(ansi.Strip(view), " > abc") {
		t.Errorf("command view missing padded input: %q", view)
	}
	if cursor == nil || cursor.Position.X != 6 || cursor.Position.Y != 0 {
		t.Fatalf("command cursor = %+v, want (6, 0)", cursor)
	}

	state.Input.Update(tea.PasteMsg{Content: strings.Repeat("x", 100)})
	state.Error = "command error with a long description"
	view, cursor = ViewCommand(state, 18, 3)
	if width, height := lipgloss.Size(view); width > 18 || height != 3 {
		t.Fatalf("command view = %dx%d, want at most 18x3 with three rows", width, height)
	}
	lines := strings.Split(ansi.Strip(view), "\n")
	if errorLine := strings.TrimSpace(lines[2]); !strings.HasPrefix(errorLine, "! command") || !strings.HasSuffix(errorLine, "...") {
		t.Errorf("expected a truncated error row: %q", errorLine)
	}
	if cursor == nil || cursor.Position.Y != 1 || cursor.Position.X >= 17 {
		t.Fatalf("cursor should remain on the final input row: %+v", cursor)
	}

	state.Input.Blur()
	if _, cursor := ViewCommand(state, 18, 3); cursor != nil {
		t.Error("unfocused command returned a cursor")
	}
}
