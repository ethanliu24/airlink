package transfer

import (
	"airlink/clients/cli/workflows"
	"airlink/internal/transfer"
	"errors"

	tea "charm.land/bubbletea/v2"
)

type SendCancelResultMsg struct {
	WorkflowId workflows.WorkflowId
	Err        error
}

func CancelSend(workflow *SendWorkflow, cancel func(transfer.TransferId) error) tea.Cmd {
	workflowId, transferId := workflow.ID, workflow.TransferID
	return func() tea.Msg {
		if cancel == nil {
			return SendCancelResultMsg{WorkflowId: workflowId, Err: errors.New("send cancellation unavailable")}
		}
		return SendCancelResultMsg{WorkflowId: workflowId, Err: cancel(transferId)}
	}
}

func (c *Model) CancelFocused(page *PageState) UpdateResult {
	workflow, ok := c.Workflows[page.WorkflowId]
	if !ok || workflow.CancelRequested {
		return UpdateResult{}
	}

	var cancelCmd tea.Cmd
	if NextMissingSendField(workflow.Request) != "" {
		delete(c.Workflows, workflow.ID)
	} else {
		// If setup is still running, cancel when it returns the engine transfer ID.
		workflow.CancelRequested = true
		if workflow.TransferID != "" {
			cancelCmd = CancelSend(workflow, c.Cancel)
		}
	}
	*page = PageState{}
	return UpdateResult{Command: cancelCmd, Focus: FocusCommand}
}

func (c *Model) handleSendCancelResult(page *PageState, msg SendCancelResultMsg) UpdateResult {
	workflow, ok := c.Workflows[msg.WorkflowId]
	if !ok || !workflow.CancelRequested {
		return UpdateResult{}
	}
	if msg.Err == nil {
		delete(c.Workflows, msg.WorkflowId)
		return UpdateResult{}
	}
	// Report the error without switching away from any newer workflow.
	workflow.CancelRequested = false
	if page.WorkflowId == "" {
		*page = PageState{WorkflowId: workflow.ID, SelectedFile: workflow.Request.AbsPath}
	}
	return UpdateResult{Err: msg.Err}
}
