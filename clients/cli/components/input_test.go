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

func TestInputCursorOptions(t *testing.T) {
	for _, virtual := range []bool{true, false} {
		input := NewInput(&InputOptions{Placeholder: "Enter a command", VirtualCursor: virtual})
		if input.VirtualCursor() != virtual {
			t.Errorf("virtual cursor = %t, want %t", input.VirtualCursor(), virtual)
		}
		if !strings.Contains(ansi.Strip(input.View()), "Enter a command") {
			t.Error("placeholder is missing from the empty input")
		}
		if input.Cursor() != nil {
			t.Error("unfocused input returned a real cursor")
		}

		input.Focus()
		if (input.Cursor() == nil) != virtual {
			t.Errorf("unexpected real cursor visibility with virtual cursor set to %t", virtual)
		}
		input.Update(tea.PasteMsg{Content: "help"})
		if strings.Contains(ansi.Strip(input.View()), "Enter a command") {
			t.Error("placeholder remained visible after typing")
		}
	}
}

func TestInputWrappingPreservesSpaces(t *testing.T) {
	input := NewInput(&InputOptions{VirtualCursor: true})
	input.Focus()
	value := "abc   def ghi"
	input.Update(tea.PasteMsg{Content: value})
	view, cursor := input.WrappedView(5, 5)
	if cursor != nil {
		t.Fatal("virtual cursor should remain part of the rendered input")
	}
	got := strings.ReplaceAll(ansi.Strip(view), "\n", "")
	if got != "> "+value+" " {
		t.Errorf("wrapped input = %q, want %q", got, "> "+value+" ")
	}
}

func TestInputValueAndClear(t *testing.T) {
	input := NewInput(&InputOptions{VirtualCursor: false})
	input.Focus()
	input.Update(tea.PasteMsg{Content: "send notes.txt"})
	if got := input.Value(); got != "send notes.txt" {
		t.Errorf("value = %q, want submitted text", got)
	}

	input.Clear()
	if got := input.Value(); got != "" {
		t.Errorf("clear left text in the input: %q", got)
	}
	if cursor := input.Cursor(); cursor == nil || cursor.Position.X != 2 {
		t.Fatalf("clear did not restore the focused cursor to the prompt: %+v", cursor)
	}

	input.Update(tea.PasteMsg{Content: "peers"})
	if got := input.Value(); got != "peers" {
		t.Errorf("input did not accept new text after clearing: %q", got)
	}
}
