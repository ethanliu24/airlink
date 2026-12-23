package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/internal/transfer"
	"errors"
	"testing"
)

func TestCancelSendCommand(t *testing.T) {
	workflow := &SendWorkflow{ID: "workflow", TransferID: "transfer"}
	failure := errors.New("cancel failed")
	var canceled transfer.TransferId
	cmd := CancelSend(workflow, func(id transfer.TransferId) error {
		canceled = id
		return failure
	})
	if canceled != "" {
		t.Fatal("cancellation ran before the command")
	}
	workflow.TransferID = "different"
	msg := cmd().(SendCancelResultMsg)
	if canceled != "transfer" || msg.WorkflowId != "workflow" || !errors.Is(msg.Err, failure) {
		t.Fatalf("unexpected cancellation result: %+v, transfer %q", msg, canceled)
	}
	if result := CancelSend(workflow, nil)().(SendCancelResultMsg); result.Err == nil {
		t.Fatal("missing cancellation callback should produce an error")
	}
}

func TestCancelFocusedWorkflow(t *testing.T) {
	var model Model
	var page PageState
	model.Update(&page, &commands.TransferSendMsg{})
	draft := page.WorkflowId
	result := model.CancelFocused(&page)
	if result.Focus != FocusCommand || result.Command != nil || model.Workflows[draft] != nil || page != (PageState{}) {
		t.Fatal("canceling a draft should clear it immediately")
	}

	var canceled transfer.TransferId
	model.Cancel = func(id transfer.TransferId) error {
		canceled = id
		return nil
	}
	model.Update(&page, &commands.TransferSendMsg{AbsPath: "/file.txt", PeerId: "peer", PeerAddr: "127.0.0.1:9000"})
	id := page.WorkflowId
	result = model.CancelFocused(&page)
	if result.Command != nil || result.Focus != FocusCommand || !model.Workflows[id].CancelRequested {
		t.Fatal("canceling during send setup should defer cancellation")
	}
	result, _ = model.Update(&page, SendResultMsg{WorkflowId: id, ID: "transfer"})
	if result.Command == nil || canceled != "" {
		t.Fatal("admitted send should schedule cancellation")
	}
	model.Update(&page, result.Command())
	if canceled != "transfer" || model.Workflows[id] != nil {
		t.Fatal("successful cancellation did not remove the workflow")
	}
}

func TestCancelFailureKeepsNewerDraft(t *testing.T) {
	failure := errors.New("cancel failed")
	model := Model{Cancel: func(transfer.TransferId) error { return failure }}
	var page PageState
	model.Update(&page, &commands.TransferSendMsg{AbsPath: "/file.txt", PeerId: "peer", PeerAddr: "127.0.0.1:9000"})
	id := page.WorkflowId
	model.Update(&page, SendResultMsg{WorkflowId: id, ID: "transfer"})
	cmd := model.CancelFocused(&page).Command
	if cmd == nil {
		t.Fatal("expected cancellation command")
	}
	model.Update(&page, &commands.TransferSendMsg{})
	draft := page
	result, _ := model.Update(&page, cmd())
	if !errors.Is(result.Err, failure) || model.Workflows[id].CancelRequested || page != draft {
		t.Fatal("failed cancellation should permit retry and preserve the newer draft")
	}
}
