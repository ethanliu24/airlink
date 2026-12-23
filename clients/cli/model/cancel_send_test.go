package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/sections"
	"airlink/clients/cli/workflows/transfer"
	engineTransfer "airlink/internal/transfer"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

var cancelKey = tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}

func TestCancelFocusedDraft(t *testing.T) {
	for _, request := range []commands.TransferSendMsg{{}, {AbsPath: "/photo.jpg"}} {
		m := newTestModel(80, 24, true)
		m.Update(&commands.TransferSendMsg{PeerId: "other-draft"})
		other := m.pageSecState.Transfers.WorkflowId
		m.Update(&request)
		page := m.pageSecState.Transfers

		m.Update(cancelKey)
		if _, exists := m.sendWorkflows[page.WorkflowId]; exists {
			t.Fatal("canceled draft is still registered")
		}
		if len(m.sendWorkflows) != 1 || m.sendWorkflows[other] == nil {
			t.Fatal("cancel affected an unrelated draft")
		}
		if m.pageSecState.Transfers.WorkflowId != "" || m.focusedSection != commandSection {
			t.Fatal("cancel did not clear the page and return focus to command")
		}
		if _, cmd := m.Update(components.FilePickerSelectedMsg{Picker: page.FilePicker, Path: "/photo.jpg"}); cmd != nil {
			t.Fatal("stale file picker selection started work after cancellation")
		}
		if _, cmd := m.Update(components.DiscoveredPeerSelectedMsg{Picker: page.PeerDiscovery, PeerID: "peer", PeerAddr: "127.0.0.1:9000"}); cmd != nil {
			t.Fatal("stale peer selection started work after cancellation")
		}
	}
}

func newCancelTestModel(t *testing.T) *Model {
	t.Helper()
	m := newTestModel(80, 24, true)
	request := commands.TransferSendMsg{
		AbsPath:  "/photo.jpg",
		PeerId:   "12345678-1234-1234-1234-123456789abc",
		PeerAddr: "127.0.0.1:9000",
	}
	if _, cmd := m.Update(&request); cmd == nil {
		t.Fatal("expected send setup command")
	}
	m.pageSecState.ActiveTab = sections.TransfersTab
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	return m
}

func TestCancelActiveSend(t *testing.T) {
	m := newCancelTestModel(t)
	id := m.pageSecState.Transfers.WorkflowId
	workflow := m.sendWorkflows[id]
	var canceled engineTransfer.TransferId
	m.cancelSend = func(id engineTransfer.TransferId) error {
		canceled = id
		return nil
	}
	m.Update(transfer.SendResultMsg{WorkflowId: id, ID: "active-transfer"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	if _, cmd := m.Update(cancelKey); cmd != nil || workflow.CancelRequested {
		t.Fatal("Ctrl+X in command focus canceled a transfer")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	_, cmd := m.Update(cancelKey)
	if cmd == nil || !workflow.CancelRequested {
		t.Fatal("expected cancellation command")
	}
	m.Update(cancelCommandResult(cmd))
	if canceled != "active-transfer" || m.sendWorkflows[id] != nil || m.pageSecState.Transfers.WorkflowId != "" || m.focusedSection != commandSection {
		t.Fatal("expected engine cancel request and cleared selection")
	}
	if _, cmd := m.Update(cancelKey); cmd != nil {
		t.Fatal("duplicate cancellation scheduled")
	}
	if view := sections.ViewPage(m.pageSecState, 58, 15); strings.Contains(view, "ctrl+x cancel") {
		t.Fatalf("unexpected canceled page: %q", view)
	}
}

func TestCancelSendWhileStarting(t *testing.T) {
	m := newCancelTestModel(t)
	id := m.pageSecState.Transfers.WorkflowId
	var canceled engineTransfer.TransferId
	m.cancelSend = func(id engineTransfer.TransferId) error {
		canceled = id
		return nil
	}
	m.Update(cancelKey)
	if !m.sendWorkflows[id].CancelRequested || m.pageSecState.Transfers.WorkflowId != "" || canceled != "" {
		t.Fatal("starting send should defer cancellation until its transfer ID is known")
	}
	_, cmd := m.Update(transfer.SendResultMsg{WorkflowId: id, ID: "later-transfer"})
	if cmd == nil {
		t.Fatal("expected cancellation after setup completed")
	}
	m.Update(cmd())
	if canceled != "later-transfer" {
		t.Fatalf("canceled %q, want later-transfer", canceled)
	}
}

func TestCancelStartingSendThatFailsSetup(t *testing.T) {
	m := newCancelTestModel(t)
	id := m.pageSecState.Transfers.WorkflowId
	m.Update(cancelKey)
	if _, cmd := m.Update(transfer.SendResultMsg{WorkflowId: id, Err: errors.New("setup failed")}); cmd != nil || m.sendWorkflows[id] != nil {
		t.Fatal("failed setup must discard the canceled workflow without calling the engine")
	}
}

func TestCancelSendFailureAllowsRetry(t *testing.T) {
	m := newCancelTestModel(t)
	id := m.pageSecState.Transfers.WorkflowId
	m.Update(transfer.SendResultMsg{WorkflowId: id, ID: "active-transfer"})
	failure := errors.New("cancel failed")
	m.cancelSend = func(engineTransfer.TransferId) error { return failure }
	_, cmd := m.Update(cancelKey)
	m.Update(cancelCommandResult(cmd))
	workflow := m.sendWorkflows[id]
	if workflow.CancelRequested || m.commandSecState.Error != failure.Error() || m.pageSecState.Transfers.WorkflowId != id {
		t.Fatal("failed cancellation should retain the send and display the error")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	if _, cmd := m.Update(cancelKey); cmd == nil {
		t.Fatal("failed cancel cannot be retried")
	}
}

func cancelCommandResult(cmd tea.Cmd) tea.Msg {
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		return batch[0]()
	}
	return msg
}
