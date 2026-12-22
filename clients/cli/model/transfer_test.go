package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/workflows/transfer"
	"errors"
	"testing"
)

func TestIncompleteSendWorkflowsPreserveRequests(t *testing.T) {
	m := newTestModel(80, 24, true)
	requests := []commands.TransferSendMsg{
		{PeerId: "12345678-1234-1234-1234-123456789abc"},
		{AbsPath: "/photo.jpg"},
	}
	for _, request := range requests {
		_, cmd := m.Update(&request)
		if cmd != nil {
			t.Fatal("incomplete request scheduled send work")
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
		if !ok || id == "" || workflow.ID != id || workflow.Status != transfer.SendDraft || workflow.Missing != missing {
			t.Fatalf("unexpected draft workflow: %+v", workflow)
		}
		delete(remaining, workflow.Request)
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

	m.Update(transfer.SendResultMsg{WorkflowID: secondWorkflow.ID, ID: "engine-transfer-2"})
	if secondWorkflow.Status != transfer.SendSending || secondWorkflow.TransferID != "engine-transfer-2" || firstWorkflow.Status != transfer.SendStarting {
		t.Fatal("second workflow result changed the wrong state")
	}
	failure := errors.New("setup failed")
	m.Update(transfer.SendResultMsg{WorkflowID: firstWorkflow.ID, Err: failure})
	if firstWorkflow.Status != transfer.SendFailed || !errors.Is(firstWorkflow.Err, failure) {
		t.Fatalf("first workflow = %+v, want failed workflow", firstWorkflow)
	}

	m.Update(transfer.SendResultMsg{WorkflowID: firstWorkflow.ID, ID: "stale-result"})
	m.Update(transfer.SendResultMsg{WorkflowID: "unknown", ID: "unknown-result"})
	if len(m.sendWorkflows) != 2 || firstWorkflow.Status != transfer.SendFailed || secondWorkflow.Status != transfer.SendSending {
		t.Fatal("stale or unknown result changed workflow state")
	}
}
