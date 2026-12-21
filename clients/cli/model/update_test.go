package model

import (
	"strings"
	"testing"

	"charm.land/bubbletea/v2"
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

func TestInvalidCommandFeedback(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()
	m.Update(tea.PasteMsg{Content: "sned"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Error("invalid command unexpectedly scheduled asynchronous work")
	}

	if got := m.commandSecState.Input.Value(); got != "sned" {
		t.Errorf("invalid command was lost: %q", got)
	}
	if m.focusedSection != commandSection {
		t.Error("command section lost focus")
	}
	if layout, _ := m.composeLayout(); !strings.Contains(layout, "! invalid command: sned") {
		t.Error("command error missing from layout")
	}
	assertCommandLayout(t, m, 4)

	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := m.commandSecState.Error; got != "invalid command: sned" {
		t.Errorf("editing changed the error: %q", got)
	}
	assertCommandLayout(t, m, 4)

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.commandSecState.Error; got != "invalid command: sne" {
		t.Errorf("new submission did not replace the error: %q", got)
	}

	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.commandSecState.Error; got != "" {
		t.Errorf("blank submission did not clear the error: %q", got)
	}
	assertCommandLayout(t, m, 3)
}

func TestEmptyCommandDoesNotShowError(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()
	m.Update(tea.PasteMsg{Content: "   "})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.commandSecState.Error != "" {
		t.Error("blank command produced an error")
	}
}

func TestLongInvalidCommandFitsTerminal(t *testing.T) {
	m := newTestModel(80, 24, false)
	m.Init()
	m.Update(tea.PasteMsg{Content: strings.Repeat("x", 5000)})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	assertCommandLayout(t, m, 15)
	layout, cursor := m.composeLayout()
	if !strings.Contains(layout, "! invalid command:") || cursor == nil || cursor.Position.Y >= m.height-2 {
		t.Fatalf("error or cursor missing from command view: cursor %+v", cursor)
	}
}
