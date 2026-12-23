package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/internal/node"
	"errors"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSendWorkflowSelection(t *testing.T) {
	const peerID = "12345678-1234-1234-1234-123456789abc"
	const peerAddr = "127.0.0.1:9000"
	path := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	model := Model{Node: &node.P2PNode{}}
	var page PageState
	model.Update(&page, &commands.TransferSendMsg{PeerId: peerID})
	id, picker := page.WorkflowId, page.FilePicker
	if id == "" || picker == nil || page.Missing != MissingFilePath {
		t.Fatal("expected file selection step")
	}
	result, _ := model.Update(&page, components.FilePickerSelectedMsg{Picker: picker, Path: path})
	if result.Focus != FocusPage || page.WorkflowId != id || page.PeerDiscovery == nil || page.Missing != MissingPeerAddr {
		t.Fatal("file selection did not advance to the recipient")
	}
	oldPeerPicker := page.PeerDiscovery
	result = model.HandleKey(&page, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if result.Command == nil || page.WorkflowId != id || page.FilePicker == nil || page.Missing != MissingFilePath {
		t.Fatal("back did not restore the file picker")
	}
	if result, _ := model.Update(&page, components.DiscoveredPeerSelectedMsg{Picker: oldPeerPicker, PeerID: peerID, PeerAddr: peerAddr}); result.Command != nil {
		t.Fatal("stale peer selection started a send")
	}
	model.Update(&page, components.FilePickerSelectedMsg{Picker: page.FilePicker, Path: path})
	if result, _ := model.Update(&page, PeerSelectedMsg{WorkflowId: id, PeerID: "different", PeerAddr: peerAddr}); result.Command != nil {
		t.Fatal("recipient inconsistent with the request started a send")
	}
	result, _ = model.Update(&page, components.DiscoveredPeerSelectedMsg{Picker: page.PeerDiscovery, PeerID: peerID, PeerAddr: peerAddr})
	workflow := model.Workflows[id]
	if result.Command == nil || page.Missing != "" || page.FilePicker != nil || page.PeerDiscovery != nil || workflow.Request != (commands.TransferSendMsg{AbsPath: path, PeerId: peerID, PeerAddr: peerAddr}) {
		t.Fatalf("unexpected completed workflow: %+v", workflow)
	}
	msg, ok := result.Command().(SendResultMsg)
	if !ok || msg.WorkflowId != id || !errors.Is(msg.Err, node.ErrNodeNotStarted) {
		t.Fatalf("unexpected send result: %+v", msg)
	}
	result, _ = model.Update(&page, msg)
	if !errors.Is(result.Err, node.ErrNodeNotStarted) || result.Focus != FocusCommand || model.Workflows[id] != nil || page != (PageState{}) {
		t.Fatal("send failure did not clear the workflow and report the error")
	}
}

func TestSendResultPreservesNewerDraft(t *testing.T) {
	var model Model
	var page PageState
	request := commands.TransferSendMsg{AbsPath: "/file.txt", PeerId: "peer", PeerAddr: "127.0.0.1:9000"}
	model.Update(&page, &request)
	first := page.WorkflowId
	model.Update(&page, &commands.TransferSendMsg{})
	draft := page
	if first == draft.WorkflowId || len(model.Workflows) != 2 {
		t.Fatal("expected two independent workflows")
	}
	failure := errors.New("send failed")
	result, _ := model.Update(&page, SendResultMsg{WorkflowId: first, Err: failure})
	if !errors.Is(result.Err, failure) || result.Focus != KeepFocus || model.Workflows[first] != nil || page != draft {
		t.Fatal("older send failure disturbed the current draft")
	}
}
