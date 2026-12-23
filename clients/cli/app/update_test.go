package app

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/views/sections"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/discovery"
	"airlink/internal/node"
	engineTransfer "airlink/internal/transfer"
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
	m.transferWorkflow.Node = &node.P2PNode{}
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
	workflow := m.transferWorkflow.Workflows[result.WorkflowId]
	if workflow == nil || workflow.TransferID != "" {
		t.Fatalf("send workflow = %+v, want starting workflow", workflow)
	}
	m.Update(result)
	if m.transferWorkflow.Workflows[result.WorkflowId] != nil || m.commandSecState.Error != node.ErrNodeNotStarted.Error() {
		t.Fatal("failed setup should remove the request and report the error")
	}
}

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
	if len(m.transferWorkflow.Workflows) != len(requests) {
		t.Fatalf("got %d workflows, want %d", len(m.transferWorkflow.Workflows), len(requests))
	}
	remaining := map[commands.TransferSendMsg]transfer.MissingSendField{
		requests[0]: transfer.MissingFilePath,
		requests[1]: transfer.MissingPeerID,
	}
	for id, workflow := range m.transferWorkflow.Workflows {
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
			m.transferWorkflow.Node = &node.P2PNode{}
			m.transferWorkflow.PeerSnapshot = func() []discovery.PeerRecord {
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
				if transfer.NextMissingSendField(m.transferWorkflow.Workflows[page.WorkflowId].Request) == "" || !strings.Contains(sections.ViewPage(m.pageSecState, 58, 15), "Choose a recipient") {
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
			workflow := m.transferWorkflow.Workflows[page.WorkflowId]
			want := commands.TransferSendMsg{AbsPath: path, PeerId: peerID, PeerAddr: peerAddr}
			if workflow.Request != want || workflow.TransferID != "" || len(m.transferWorkflow.Workflows) != 1 {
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
	m.transferWorkflow.PeerSnapshot = func() []discovery.PeerRecord {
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
	workflow := m.transferWorkflow.Workflows[page.WorkflowId]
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
	if updated.WorkflowId != page.WorkflowId || updated.PeerDiscovery == nil || updated.SelectedFile != second || workflow.Request.AbsPath != second || workflow.Request.PeerId != peerID || len(m.transferWorkflow.Workflows) != 1 {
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
	if first == nil || second == nil || len(m.transferWorkflow.Workflows) != 2 {
		t.Fatal("expected two independent send workflows")
	}
	var firstWorkflow, secondWorkflow *transfer.SendWorkflow
	for _, workflow := range m.transferWorkflow.Workflows {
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
	if m.transferWorkflow.Workflows[firstWorkflow.ID] != nil || m.commandSecState.Error != failure.Error() {
		t.Fatal("failed setup should remove the request and report the error")
	}

	m.Update(transfer.SendResultMsg{WorkflowId: firstWorkflow.ID, ID: "stale-result"})
	m.Update(transfer.SendResultMsg{WorkflowId: "unknown", ID: "unknown-result"})
	if len(m.transferWorkflow.Workflows) != 1 || m.transferWorkflow.Workflows[firstWorkflow.ID] != nil || secondWorkflow.TransferID != "engine-transfer-2" {
		t.Fatal("stale or unknown result changed workflow state")
	}
}

var cancelKey = tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}

func TestCancelFocusedDraft(t *testing.T) {
	for _, request := range []commands.TransferSendMsg{{}, {AbsPath: "/photo.jpg"}} {
		m := newTestModel(80, 24, true)
		m.Update(&commands.TransferSendMsg{PeerId: "other-draft"})
		other := m.pageSecState.Transfers.WorkflowId
		m.Update(&request)
		page := m.pageSecState.Transfers

		m.Update(cancelKey)
		if _, exists := m.transferWorkflow.Workflows[page.WorkflowId]; exists {
			t.Fatal("canceled draft is still registered")
		}
		if len(m.transferWorkflow.Workflows) != 1 || m.transferWorkflow.Workflows[other] == nil {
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
	workflow := m.transferWorkflow.Workflows[id]
	var canceled engineTransfer.TransferId
	m.transferWorkflow.Cancel = func(id engineTransfer.TransferId) error {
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
	if canceled != "active-transfer" || m.transferWorkflow.Workflows[id] != nil || m.pageSecState.Transfers.WorkflowId != "" || m.focusedSection != commandSection {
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
	m.transferWorkflow.Cancel = func(id engineTransfer.TransferId) error {
		canceled = id
		return nil
	}
	m.Update(cancelKey)
	if !m.transferWorkflow.Workflows[id].CancelRequested || m.pageSecState.Transfers.WorkflowId != "" || canceled != "" {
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
	if _, cmd := m.Update(transfer.SendResultMsg{WorkflowId: id, Err: errors.New("setup failed")}); cmd != nil || m.transferWorkflow.Workflows[id] != nil {
		t.Fatal("failed setup must discard the canceled workflow without calling the engine")
	}
}

func TestCancelSendFailureAllowsRetry(t *testing.T) {
	m := newCancelTestModel(t)
	id := m.pageSecState.Transfers.WorkflowId
	m.Update(transfer.SendResultMsg{WorkflowId: id, ID: "active-transfer"})
	failure := errors.New("cancel failed")
	m.transferWorkflow.Cancel = func(engineTransfer.TransferId) error { return failure }
	_, cmd := m.Update(cancelKey)
	m.Update(cancelCommandResult(cmd))
	workflow := m.transferWorkflow.Workflows[id]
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

func TestPeerDiscoveryRefreshesPendingPage(t *testing.T) {
	m := newTestModel(80, 24, true)
	var peers []discovery.PeerRecord
	m.transferWorkflow.PeerSnapshot = func() []discovery.PeerRecord { return peers }

	_, cmd := m.Update(&commands.TransferSendMsg{AbsPath: "/photo.jpg"})
	picker := m.pageSecState.Transfers.PeerDiscovery
	if cmd == nil || picker == nil || m.focusedSection != pageSection {
		t.Fatal("expected discovery page and refresh command")
	}
	if view := sections.ViewPage(m.pageSecState, 58, 15); !strings.Contains(view, "No matching peers") {
		t.Fatalf("missing empty state: %q", view)
	}

	peers = []discovery.PeerRecord{{Peer: discovery.Peer{
		Id: "peer-id", Name: "MacBook", Address: &net.UDPAddr{IP: net.ParseIP("192.168.1.12"), Port: 2222},
	}}}
	_, next := m.Update(transfer.PeerDiscoveryRefreshMsg{Picker: picker})
	if next == nil || !strings.Contains(sections.ViewPage(m.pageSecState, 58, 15), "MacBook") {
		t.Fatal("live refresh did not update the table")
	}

	// A refresh belonging to a replaced workflow must not affect the new one.
	m.Update(&commands.TransferSendMsg{AbsPath: "/another.jpg", PeerId: "different-peer"})
	if _, cmd := m.Update(transfer.PeerDiscoveryRefreshMsg{Picker: picker}); cmd != nil {
		t.Fatal("stale refresh scheduled another timer")
	}
	if view := sections.ViewPage(m.pageSecState, 58, 15); strings.Contains(view, "MacBook") {
		t.Fatal("peer that does not match the new request appeared in the table")
	}
	if _, cmd := m.Update(components.DiscoveredPeerSelectedMsg{Picker: picker, PeerID: "peer-id", PeerAddr: "192.168.1.12:2222"}); cmd != nil {
		t.Fatal("stale selection scheduled a transfer")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.focusedSection != commandSection {
		t.Fatal("escape did not return focus to the command")
	}
}
