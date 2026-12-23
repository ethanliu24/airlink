package app

import (
	"airlink/clients/cli/views/sections"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestCommandInputReceivesKeysWhenFocused(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()

	updated, _ := m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
	if updated != m {
		t.Fatal("Update returned a different model")
	}
	if !strings.Contains(m.commandSecState.Input.View(), "a") {
		t.Fatal("focused command input did not receive the key")
	}

	m.focusedSection = pageSection
	before := m.commandSecState.Input.View()
	m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	m.Update(tea.PasteMsg{Content: "ignored"})
	if got := m.commandSecState.Input.View(); got != before {
		t.Errorf("unfocused command input changed: %q", got)
	}

	m.focusedSection = commandSection
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if strings.Contains(m.commandSecState.Input.View(), "a") {
		t.Error("backspace did not delete the input character")
	}
}

func TestGlobalQuitFromAnySection(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()

	for _, section := range []layoutSection{commandSection, pageSection, profileSection, transfersSection, notificationsSection} {
		m.focusedSection = section
		_, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		if cmd == nil {
			t.Errorf("section %d: expected quit command", section)
			continue
		}
		if _, ok := cmd().(tea.QuitMsg); !ok {
			t.Errorf("section %d: expected quit message", section)
		}
	}
}

func TestGlobalTabSwitchFromAnySection(t *testing.T) {
	bindings := []struct {
		mod      tea.KeyMod
		previous rune
		next     rune
	}{
		{tea.ModAlt | tea.ModSuper, tea.KeyLeft, tea.KeyRight},
		{tea.ModCtrl, tea.KeyPgUp, tea.KeyPgDown},
		{0, tea.KeyF7, tea.KeyF9},
	}
	for _, binding := range bindings {
		for _, section := range []layoutSection{commandSection, pageSection, profileSection, transfersSection, notificationsSection} {
			m := newTestModel(80, 24, false)
			m.Init()
			m.Update(tea.PasteMsg{Content: "transfer send"})
			m.focusedSection = section
			before := m.commandSecState.Input.Value()
			for _, step := range []struct {
				key  rune
				want sections.Tab
			}{
				{binding.next, sections.TransfersTab},
				{binding.next, sections.PeersTab},
				{binding.previous, sections.TransfersTab},
				{binding.previous, sections.HomeTab},
				{binding.previous, sections.HelpTab},
				{binding.next, sections.HomeTab},
			} {
				msg := tea.KeyPressMsg{Code: step.key, Mod: binding.mod}
				_, cmd := m.Update(msg)
				if cmd != nil || m.pageSecState.ActiveTab != step.want {
					t.Fatalf("section %d, %s selected %q, want %q", section, msg.Keystroke(), m.pageSecState.ActiveTab, step.want)
				}
				if m.focusedSection != section || m.commandSecState.Input.Value() != before {
					t.Fatal("tab shortcut changed focus or command input")
				}
			}
		}
	}
}

func TestUnmodifiedArrowsDoNotSwitchTabs(t *testing.T) {
	m := newTestModel(80, 24, false)
	m.Init()
	m.pageSecState.ActiveTab = sections.PeersTab
	m.Update(tea.PasteMsg{Content: "ab"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.pageSecState.ActiveTab != sections.PeersTab {
		t.Error("unmodified arrow changed the current tab")
	}
	if got := m.commandSecState.Input.Value(); got != "axb" {
		t.Errorf("command input = %q, want axb", got)
	}
}
