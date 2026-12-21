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
