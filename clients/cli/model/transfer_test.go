package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/sections"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/discovery"
	"airlink/internal/node"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestIncompleteSendWorkflowsPreserveRequests(t *testing.T) {
	m := newTestModel(80, 24, true)
	requests := []commands.TransferSendMsg{
		{PeerId: "12345678-1234-1234-1234-123456789abc"},
		{AbsPath: "/photo.jpg"},
	}
	for _, request := range requests {
		_, cmd := m.Update(&request)
		if request.AbsPath == "" {
			if cmd == nil {
				t.Fatal("expected file picker initialization")
			}
			if _, ok := cmd().(components.FilePickerLoadedMsg); !ok {
				t.Fatal("expected directory load for incomplete request")
			}
		}
	}
	if len(m.sendWorkflows) != len(requests) {
		t.Fatalf("got %d workflows, want %d", len(m.sendWorkflows), len(requests))
	}
	remaining := map[commands.TransferSendMsg]transfer.MissingSendField{
		requests[0]: transfer.MissingFilePath,
		requests[1]: transfer.MissingPeerID,
	}
	for id, workflow := range m.sendWorkflows {
		missing, ok := remaining[workflow.Request]
		if !ok || id == "" || workflow.ID != id || workflow.TransferID != "" || transfer.NextMissingSendField(workflow.Request) != missing {
			t.Fatalf("unexpected draft workflow: %+v", workflow)
		}
		delete(remaining, workflow.Request)
	}
}

func TestInteractiveSendWorkflow(t *testing.T) {
	const peerID = "12345678-1234-1234-1234-123456789abc"
	const peerAddr = "127.0.0.1:9000"
	path := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(path, []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		request commands.TransferSendMsg
	}{
		{"all fields missing", commands.TransferSendMsg{}},
		{"file supplied", commands.TransferSendMsg{AbsPath: path}},
		{"recipient supplied", commands.TransferSendMsg{PeerId: peerID, PeerAddr: peerAddr}},
		{"peer ID supplied", commands.TransferSendMsg{AbsPath: path, PeerId: peerID}},
		{"peer address supplied", commands.TransferSendMsg{AbsPath: path, PeerAddr: peerAddr}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel(80, 24, true)
			m.node = &node.P2PNode{}
			m.peerSnapshot = func() []discovery.PeerRecord {
				return []discovery.PeerRecord{{Peer: discovery.Peer{
					Id: peerID, Name: "Desktop PC", Address: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9000},
				}}}
			}
			_, cmd := m.Update(&tt.request)
			page := m.pageSecState.Transfers
			if page.WorkflowId == "" || m.pageSecState.ActiveTab != sections.TransfersTab {
				t.Fatal("incomplete request should open the Transfers page")
			}
			if tt.request.AbsPath == "" {
				if cmd == nil || page.FilePicker == nil {
					t.Fatal("expected file picker initialization")
				}
				m.Update(cmd())
				if page.Missing != transfer.MissingFilePath || !strings.Contains(sections.ViewPage(m.pageSecState, 58, 15), "Choose a file") {
					t.Fatal("expected file picker step")
				}
				layout, _ := m.composeLayout()
				if width, height := lipgloss.Size(layout); width != m.width || height != m.height || !strings.Contains(layout, "Path:") {
					t.Fatalf("file picker layout = %dx%d, expected %dx%d and editable path", width, height, m.width, m.height)
				}
				// Select the file by entering its full path in the real picker.
				m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
				m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
				m.Update(tea.PasteMsg{Content: path})
				_, openCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if openCmd == nil {
					t.Fatal("expected the file picker to open the submitted path")
				}
				_, selectedCmd := m.Update(openCmd())
				if selectedCmd == nil {
					t.Fatal("expected a file selection message")
				}
				_, cmd = m.Update(selectedCmd())
			}
			if tt.request.PeerId == "" || tt.request.PeerAddr == "" {
				if transfer.NextMissingSendField(m.sendWorkflows[page.WorkflowId].Request) == "" || !strings.Contains(sections.ViewPage(m.pageSecState, 58, 15), "Choose a recipient") {
					t.Fatal("expected recipient picker step before sending")
				}
				layout, _ := m.composeLayout()
				if width, height := lipgloss.Size(layout); width != m.width || height != m.height || !strings.Contains(layout, "Desktop PC") {
					t.Fatalf("recipient picker layout = %dx%d, expected %dx%d and discovered peer", width, height, m.width, m.height)
				}
				_, selectedCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if selectedCmd == nil {
					t.Fatal("expected peer selection from the table")
				}
				_, cmd = m.Update(selectedCmd())
			}
			if cmd == nil {
				t.Fatal("complete request should schedule a send")
			}
			workflow := m.sendWorkflows[page.WorkflowId]
			want := commands.TransferSendMsg{AbsPath: path, PeerId: peerID, PeerAddr: peerAddr}
			if workflow.Request != want || workflow.TransferID != "" || len(m.sendWorkflows) != 1 {
				t.Fatalf("unexpected completed request: %+v", workflow)
			}
			activePage := m.pageSecState.Transfers
			if activePage.WorkflowId != workflow.ID || activePage.Missing != "" || activePage.FilePicker != nil || activePage.PeerDiscovery != nil {
				t.Fatal("send setup did not replace the picker with the active transfer page")
			}
			msg := cmd()
			if batch, ok := msg.(tea.BatchMsg); ok {
				msg = batch[0]() // Send setup precedes the focus command.
			}
			result, ok := msg.(transfer.SendResultMsg)
			if !ok || result.WorkflowId != workflow.ID || !errors.Is(result.Err, node.ErrNodeNotStarted) {
				t.Fatalf("send result = %+v, want send to have reached the node", result)
			}
		})
	}
}

func TestSendWorkflowReselectsFile(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first.txt")
	second := filepath.Join(dir, "second.txt")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const peerID = "12345678-1234-1234-1234-123456789abc"
	m := newTestModel(80, 24, true)
	m.peerSnapshot = func() []discovery.PeerRecord {
		return []discovery.PeerRecord{{Peer: discovery.Peer{Id: peerID, Name: "Desktop", Address: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9000}}}}
	}
	m.Update(&commands.TransferSendMsg{AbsPath: first, PeerId: peerID})
	page := m.pageSecState.Transfers
	if page.PeerDiscovery == nil || page.SelectedFile != first || !strings.Contains(sections.ViewPage(m.pageSecState, 58, 15), "File: first.txt") {
		t.Fatal("recipient page did not show the selected file")
	}

	_, backCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if backCmd == nil || m.pageSecState.Transfers.FilePicker == nil || m.pageSecState.Transfers.WorkflowId != page.WorkflowId {
		t.Fatal("back did not reopen the file picker for the same workflow")
	}
	workflow := m.sendWorkflows[page.WorkflowId]
	if workflow.Request.AbsPath != first || workflow.Request.PeerId != peerID || workflow.TransferID != "" {
		t.Fatalf("back modified the pending request: %+v", workflow)
	}
	if _, cmd := m.Update(components.DiscoveredPeerSelectedMsg{Picker: page.PeerDiscovery, PeerID: peerID, PeerAddr: "127.0.0.1:9000"}); cmd != nil {
		t.Fatal("stale peer selection started a transfer while reselecting the file")
	}
	_, _ = m.Update(backCmd())
	if view := ansi.Strip(sections.ViewPage(m.pageSecState, 58, 15)); !strings.Contains(view, "> first.txt") {
		t.Fatalf("file picker should highlight the previously selected file: %q", view)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, openCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if openCmd == nil {
		t.Fatal("expected file open command")
	}
	_, selectionCmd := m.Update(openCmd())
	if selectionCmd == nil {
		t.Fatal("expected file selection command")
	}
	m.Update(selectionCmd())
	updated := m.pageSecState.Transfers
	if updated.WorkflowId != page.WorkflowId || updated.PeerDiscovery == nil || updated.SelectedFile != second || workflow.Request.AbsPath != second || workflow.Request.PeerId != peerID || len(m.sendWorkflows) != 1 {
		t.Fatalf("unexpected workflow after reselecting: %+v, page %+v", workflow, updated)
	}
	if view := sections.ViewPage(m.pageSecState, 58, 15); !strings.Contains(view, "File: second.txt") || strings.Contains(view, "File: first.txt") {
		t.Fatalf("recipient page did not update the file summary: %q", view)
	}
}

func TestSendResultsRouteToTheirWorkflows(t *testing.T) {
	m := newTestModel(80, 24, true)
	request := commands.TransferSendMsg{
		AbsPath:  "/photo.jpg",
		PeerId:   "12345678-1234-1234-1234-123456789abc",
		PeerAddr: "127.0.0.1:9000",
	}
	_, first := m.Update(&request)
	request.AbsPath = "/another.jpg"
	_, second := m.Update(&request)
	if first == nil || second == nil || len(m.sendWorkflows) != 2 {
		t.Fatal("expected two independent send workflows")
	}
	var firstWorkflow, secondWorkflow *transfer.SendWorkflow
	for _, workflow := range m.sendWorkflows {
		if workflow.Request.AbsPath == "/photo.jpg" {
			firstWorkflow = workflow
		} else {
			secondWorkflow = workflow
		}
	}
	if firstWorkflow == nil || secondWorkflow == nil {
		t.Fatal("expected both requests to be preserved")
	}

	m.Update(transfer.SendResultMsg{WorkflowId: secondWorkflow.ID, ID: "engine-transfer-2"})
	if secondWorkflow.TransferID != "engine-transfer-2" || firstWorkflow.TransferID != "" {
		t.Fatal("second workflow result changed the wrong state")
	}
	failure := errors.New("setup failed")
	m.Update(transfer.SendResultMsg{WorkflowId: firstWorkflow.ID, Err: failure})
	if m.sendWorkflows[firstWorkflow.ID] != nil || m.commandSecState.Error != failure.Error() {
		t.Fatal("failed setup should remove the request and report the error")
	}

	m.Update(transfer.SendResultMsg{WorkflowId: firstWorkflow.ID, ID: "stale-result"})
	m.Update(transfer.SendResultMsg{WorkflowId: "unknown", ID: "unknown-result"})
	if len(m.sendWorkflows) != 1 || m.sendWorkflows[firstWorkflow.ID] != nil || secondWorkflow.TransferID != "engine-transfer-2" {
		t.Fatal("stale or unknown result changed workflow state")
	}
}
