package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/sections"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/node"
	"errors"
	"os"
	"path/filepath"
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

func TestInvalidCommandFeedback(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()
	m.Update(tea.PasteMsg{Content: "sned"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Error("invalid command unexpectedly scheduled asynchronous work")
	}

	if got := m.commandSecState.Input.Value(); got != "" {
		t.Errorf("invalid command was not cleared: %q", got)
	}
	if m.focusedSection != commandSection {
		t.Error("command section lost focus")
	}
	if layout, _ := m.composeLayout(); !strings.Contains(layout, "! invalid command: sned") {
		t.Error("command error missing from layout")
	}
	assertCommandLayout(t, m, 4)

	m.Update(tea.PasteMsg{Content: "sne"})
	if got := m.commandSecState.Error; got != "invalid command: sned" {
		t.Errorf("editing changed the error: %q", got)
	}
	assertCommandLayout(t, m, 4)

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.commandSecState.Error; got != "invalid command: sne" {
		t.Errorf("new submission did not replace the error: %q", got)
	}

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
	assertCommandLayout(t, m, 4)
	layout, cursor := m.composeLayout()
	if !strings.Contains(layout, "! invalid command:") || cursor == nil || cursor.Position.Y >= m.height-2 {
		t.Fatalf("error or cursor missing from command view: cursor %+v", cursor)
	}
}

func TestTransferCommandSubmission(t *testing.T) {
	path, err := filepath.Abs("photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		input string
		want  commands.TransferSendMsg
	}{
		{"empty transfer", "transfer send", commands.TransferSendMsg{}},
		{"file only", "transfer send photo.jpg", commands.TransferSendMsg{AbsPath: path}},
		{"all arguments", "transfer send --peer-id=abc --peer-addr=127.0.0.1:9000 photo.jpg", commands.TransferSendMsg{AbsPath: path, PeerId: "abc", PeerAddr: "127.0.0.1:9000"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel(80, 24, true)
			m.Init()
			m.Update(tea.PasteMsg{Content: "transfer"})
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.commandSecState.Error == "" {
				t.Fatal("expected an error before the valid submission")
			}

			m.Update(tea.PasteMsg{Content: tt.input})
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd == nil {
				t.Fatal("valid transfer command did not schedule a message")
			}
			msg := cmd()
			got, ok := msg.(*commands.TransferSendMsg)
			if !ok || got == nil || *got != tt.want {
				t.Errorf("command returned %T (%+v), want %+v", msg, msg, tt.want)
			}
			if got := m.commandSecState.Input.Value(); got != "" {
				t.Errorf("command input was not cleared: %q", got)
			}
			if got := m.commandSecState.Error; got != "" {
				t.Errorf("valid command did not clear the previous error: %q", got)
			}
			if m.focusedSection != commandSection {
				t.Error("command section lost focus")
			}
			assertCommandLayout(t, m, 3)
		})
	}
}

func TestTransferCommandFlagErrorFeedback(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"transfer send --unknown", "flag provided but not defined"},
		{"transfer send --peer-id", "flag needs an argument"},
		{"transfer send first.jpg second.jpg", "too many positional arguments"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			m := newTestModel(80, 24, true)
			m.Init()
			m.Update(tea.PasteMsg{Content: tt.input})
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd != nil {
				t.Error("invalid transfer unexpectedly scheduled a message")
			}
			if got := m.commandSecState.Error; !strings.HasPrefix(got, "flag parse error: ") || !strings.Contains(got, tt.want) {
				t.Errorf("command error = %q, want flag parse error containing %q", got, tt.want)
			}
			if got := m.commandSecState.Input.Value(); got != "" {
				t.Errorf("invalid transfer input was not cleared: %q", got)
			}
			if layout, _ := m.composeLayout(); !strings.Contains(layout, "! flag parse error:") {
				t.Error("flag error missing from layout")
			}
			assertCommandLayout(t, m, 4)
		})
	}
}

func TestTransferCommandDispatch(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.node = &node.P2PNode{}
	m.Init()
	path := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(path, []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.PasteMsg{Content: "transfer send --peer-id=12345678-1234-1234-1234-123456789abc --peer-addr=127.0.0.1:9000 " + path})
	_, parseCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if parseCmd == nil {
		t.Fatal("expected command submission to emit a message")
	}
	_, sendCmd := m.Update(parseCmd())
	if sendCmd == nil {
		t.Fatal("expected transfer message to schedule a send")
	}
	result, ok := sendCmd().(transfer.SendResultMsg)
	if !ok || result.ID != "" || !errors.Is(result.Err, node.ErrNodeNotStarted) {
		t.Fatalf("send result = %+v, want node.ErrNodeNotStarted", result)
	}
	workflow := m.sendWorkflows[result.WorkflowId]
	if workflow == nil || workflow.TransferID != "" {
		t.Fatalf("send workflow = %+v, want starting workflow", workflow)
	}
	m.Update(result)
	if m.sendWorkflows[result.WorkflowId] != nil || m.commandSecState.Error != node.ErrNodeNotStarted.Error() {
		t.Fatal("failed setup should remove the request and report the error")
	}
}
