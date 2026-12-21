package model

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/sections"
	"slices"
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

func newTestModel(width, height int, virtualCursor bool) *Model {
	return &Model{
		width:                 width,
		height:                height,
		focusedSection:        commandSection,
		pageSecState:          &sections.PageState{},
		profileSecState:       &sections.ProfileState{},
		transfersSecState:     &sections.TransfersState{},
		notificationsSecState: &sections.NotificationsState{},
		commandSecState: &sections.CommandState{
			Input: components.NewInput(&components.InputOptions{VirtualCursor: virtualCursor}),
		},
	}
}

func TestComposeLayoutFitsTerminal(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {81, 25}, {120, 40}, {160, 60}} {
		m := newTestModel(size[0], size[1], true)
		layout, _ := m.composeLayout()
		width, height := lipgloss.Size(layout)
		if width != m.width || height != m.height {
			t.Errorf("terminal %dx%d: rendered %dx%d", m.width, m.height, width, height)
		}
	}
}

func TestComposeLayoutSmallTerminal(t *testing.T) {
	for _, size := range [][2]int{{79, 24}, {80, 23}, {40, 10}, {1, 1}} {
		m := newTestModel(size[0], size[1], true)
		layout, _ := m.composeLayout()
		width, height := lipgloss.Size(layout)
		if width > m.width || height > m.height {
			t.Errorf("terminal %dx%d: fallback rendered %dx%d", m.width, m.height, width, height)
		}
		if m.width >= 40 && !strings.Contains(layout, "Terminal too small") {
			t.Errorf("terminal %dx%d: missing resize message", m.width, m.height)
		}
	}
}

func TestSplit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		total int
		sizes []splitSize
		want  []int
	}{
		{"percentages", 81, []splitSize{{weight: 0.75}, {weight: 0.25}}, []int{60, 21}},
		{"fixed and weighted", 100, []splitSize{{weight: 0.25}, {fixed: 20}, {weight: 0.75}}, []int{20, 20, 60}},
		{"minimum", 24, []splitSize{{weight: 0.18, min: 6}, {weight: 0.82}, {fixed: 4}}, []int{6, 14, 4}},
		{"odd total", 101, []splitSize{{weight: 0.1}, {weight: 0.2}, {weight: 0.7}}, []int{10, 20, 71}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := split(tc.total, tc.sizes...)
			if !slices.Equal(got, tc.want) {
				t.Errorf("split = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCommandLayoutWrapsAndResizes(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()
	assertCommandLayout(t, m, 3)

	m.Update(tea.PasteMsg{Content: strings.Repeat("x", 200)})
	assertCommandLayout(t, m, 5)

	m.Update(tea.WindowSizeMsg{Width: 160, Height: 24})
	assertCommandLayout(t, m, 4)

	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	assertCommandLayout(t, m, 5)

	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	assertCommandLayout(t, m, 3)
}

func TestCommandLayoutScrollsWithinTerminal(t *testing.T) {
	m := newTestModel(80, 24, false)
	m.Init()
	m.Update(tea.PasteMsg{Content: strings.Repeat("x", 5000)})
	assertCommandLayout(t, m, 15)

	layout, cursor := m.composeLayout()
	if strings.Contains(layout, "> ") {
		t.Error("expected the start of a long command to scroll out of view")
	}
	if cursor == nil || cursor.Position.Y != m.height-2 || cursor.Position.X >= m.width-1 {
		t.Fatalf("cursor should be inside the bottom row of the command section: %+v", cursor)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	layout, cursor = m.composeLayout()
	if !strings.Contains(layout, "> ") {
		t.Error("expected Home to scroll back to the command prompt")
	}
	if cursor == nil || cursor.Position.X != 4 || cursor.Position.Y != 10 {
		t.Fatalf("cursor should be at the start of the command: %+v", cursor)
	}
}

func TestCommandCursorBlinks(t *testing.T) {
	m := newTestModel(80, 24, true)
	cmd := m.Init()
	if cmd == nil {
		t.Fatal("expected initial blink command")
	}
	before := m.View().Content
	_, next := m.Update(cmd())
	if next == nil {
		t.Fatal("expected next blink command")
	}
	if m.View().Content == before {
		t.Error("expected the rendered cursor to change after blinking")
	}
}

func assertCommandLayout(t *testing.T, m *Model, wantHeight int) {
	t.Helper()
	layout, _ := m.composeLayout()
	width, height := lipgloss.Size(layout)
	if width != m.width || height != m.height {
		t.Fatalf("terminal %dx%d: rendered %dx%d", m.width, m.height, width, height)
	}
	if !strings.Contains(layout, "page") {
		t.Error("main page disappeared")
	}
	lines := strings.Split(layout, "\n")
	for row := len(lines) - 1; row >= 0; row-- {
		if strings.HasPrefix(lines[row], "╭") {
			if got := len(lines) - row; got != wantHeight {
				t.Errorf("command height = %d, want %d", got, wantHeight)
			}
			return
		}
	}
	t.Fatal("command section border missing")
}
