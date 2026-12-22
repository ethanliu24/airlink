package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/workflows/transfer"

	"charm.land/bubbletea/v2"
	"github.com/google/uuid"
)

func (m *Model) startSendWorkflow(request commands.TransferSendMsg) tea.Cmd {
	workflow := &transfer.SendWorkflow{
		ID:      uuid.NewString(),
		Request: request,
		Status:  transfer.SendDraft,
		Missing: transfer.NextMissingSendField(request),
	}
	if m.sendWorkflows == nil {
		m.sendWorkflows = make(map[string]*transfer.SendWorkflow)
	}
	m.sendWorkflows[workflow.ID] = workflow
	if workflow.Missing != "" {
		// TODO expose drafts and prompt for the missing field.
		return nil
	}

	workflow.Status = transfer.SendStarting
	workflowID := workflow.ID
	n := m.node
	return func() tea.Msg {
		id, err := transfer.Send(n, request)
		return transfer.SendResultMsg{WorkflowID: workflowID, ID: id, Err: err}
	}
}

func (m *Model) handleSendResult(msg transfer.SendResultMsg) {
	workflow, ok := m.sendWorkflows[msg.WorkflowID]
	if !ok || workflow.Status != transfer.SendStarting {
		return
	}

	if msg.Err != nil {
		workflow.Status = transfer.SendFailed
		workflow.Err = msg.Err
		return
	}

	workflow.TransferID = msg.ID
	workflow.Status = transfer.SendSending
}
