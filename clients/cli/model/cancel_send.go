package model

import (
	"airlink/clients/cli/pages"
	"airlink/clients/cli/workflows"
	"airlink/clients/cli/workflows/transfer"
	"errors"

	tea "charm.land/bubbletea/v2"
)

type sendCancelResultMsg struct {
	workflowId workflows.WorkflowId
	err        error
}

func (m *Model) cancelFocusedSend() tea.Cmd {
	workflow, ok := m.sendWorkflows[m.pageSecState.Transfers.WorkflowId]
	if !ok || workflow.CancelRequested {
		return nil
	}

	var cancelCmd tea.Cmd
	if transfer.NextMissingSendField(workflow.Request) != "" {
		delete(m.sendWorkflows, workflow.ID)
	} else {
		// If setup is still running, cancel when it returns the engine transfer ID.
		workflow.CancelRequested = true
		if workflow.TransferID != "" {
			cancelCmd = m.cancelAdmittedSend(workflow)
		}
	}
	m.pageSecState.Transfers = pages.TransfersState{}
	return tea.Batch(cancelCmd, m.focusCommand())
}

func (m *Model) cancelAdmittedSend(workflow *transfer.SendWorkflow) tea.Cmd {
	workflowId, transferId := workflow.ID, workflow.TransferID
	cancel := m.cancelSend
	return func() tea.Msg {
		if cancel == nil {
			return sendCancelResultMsg{workflowId: workflowId, err: errors.New("send cancellation unavailable")}
		}
		return sendCancelResultMsg{workflowId: workflowId, err: cancel(transferId)}
	}
}

func (m *Model) handleSendCancelResult(msg sendCancelResultMsg) {
	workflow, ok := m.sendWorkflows[msg.workflowId]
	if !ok || !workflow.CancelRequested {
		return
	}
	if msg.err == nil {
		delete(m.sendWorkflows, msg.workflowId)
		return
	}
	// Report the error without switching away from any newer workflow.
	workflow.CancelRequested = false
	if m.pageSecState.Transfers.WorkflowId == "" {
		m.pageSecState.Transfers = pages.TransfersState{WorkflowId: workflow.ID, SelectedFile: workflow.Request.AbsPath}
	}
	m.commandSecState.Error = msg.err.Error()
}
