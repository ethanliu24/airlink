package components

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestInputCharLimit(t *testing.T) {
	for _, tc := range []struct {
		limit int
		want  string
	}{
		{0, "abcdef"},
		{-1, "abcdef"},
		{3, "abc"},
	} {
		input := NewInput(&InputOptions{VirtualCursor: true, CharLimit: tc.limit})
		input.Focus()
		input.Update(tea.PasteMsg{Content: "abcdef"})
		if got := input.ti.Value(); got != tc.want {
			t.Errorf("limit %d: value = %q, want %q", tc.limit, got, tc.want)
		}
	}
}

func TestInputWrappedView(t *testing.T) {
	input := NewInput(&InputOptions{})
	input.Focus()
	input.Update(tea.PasteMsg{Content: "界界界界界界"})
	view, cursor := input.WrappedView(6, 2)
	if width, height := lipgloss.Size(view); width > 6 || height != 2 {
		t.Fatalf("wrapped view = %dx%d, want at most 6x2", width, height)
	}
	if cursor == nil || cursor.Position.X != 2 || cursor.Position.Y != 1 {
		t.Fatalf("unexpected wrapped cursor: %+v", cursor)
	}
	if strings.Contains(ansi.Strip(view), "> ") {
		t.Error("expected the prompt to scroll out of view")
	}

	input.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	view, cursor = input.WrappedView(6, 2)
	if !strings.HasPrefix(ansi.Strip(view), "> ") {
		t.Error("expected the prompt to be visible after Home")
	}
	if cursor == nil || cursor.Position.X != 2 || cursor.Position.Y != 0 {
		t.Fatalf("unexpected home cursor: %+v", cursor)
	}
}
