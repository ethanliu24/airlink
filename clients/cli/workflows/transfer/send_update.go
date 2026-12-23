package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/workflows"

	tea "charm.land/bubbletea/v2"
)

func (c *Model) startSendWorkflow(page *PageState, request commands.TransferSendMsg) UpdateResult {
	workflow := &SendWorkflow{
		ID:      workflows.NewWorkflowId(),
		Request: request,
	}

	if c.Workflows == nil {
		c.Workflows = make(map[workflows.WorkflowId]*SendWorkflow)
	}

	c.Workflows[workflow.ID] = workflow
	return c.advanceSendWorkflow(page, workflow)
}

func (c *Model) advanceSendWorkflow(page *PageState, workflow *SendWorkflow) UpdateResult {
	if missing := NextMissingSendField(workflow.Request); missing != "" {
		return c.showSendStep(page, workflow, missing)
	}

	// Keep the selected workflow accessible after send setup begins.
	if page.WorkflowId == workflow.ID || page.Missing == "" {
		*page = PageState{WorkflowId: workflow.ID, SelectedFile: workflow.Request.AbsPath}
	}
	workflowId := workflow.ID
	request := workflow.Request
	n := c.Node

	sendCmd := func() tea.Msg {
		id, err := Send(n, request)
		return SendResultMsg{WorkflowId: workflowId, ID: id, Err: err}
	}
	return UpdateResult{Command: sendCmd}
}

func (c *Model) showSendStep(page *PageState, workflow *SendWorkflow, step MissingSendField) UpdateResult {
	*page = PageState{
		WorkflowId:   workflow.ID,
		Missing:      step,
		SelectedFile: workflow.Request.AbsPath,
	}
	if step == MissingFilePath {
		picker := components.NewFilePicker()
		page.FilePicker = picker
		if workflow.Request.AbsPath != "" {
			return UpdateResult{Command: picker.InitAtFile(workflow.Request.AbsPath), Focus: FocusPage}
		}
		return UpdateResult{Command: picker.Init(), Focus: FocusPage}
	}

	picker := components.NewPeerDiscovery(workflow.Request.PeerId, workflow.Request.PeerAddr)
	page.PeerDiscovery = picker
	return UpdateResult{Command: c.refreshPeerDiscovery(picker), Focus: FocusPage}
}

func (c *Model) backToFilePicker(page *PageState) UpdateResult {
	workflow, ok := c.Workflows[page.WorkflowId]
	if !ok || page.PeerDiscovery == nil {
		return UpdateResult{}
	}
	return c.showSendStep(page, workflow, MissingFilePath)
}

func (c *Model) handleFileSelected(page *PageState, msg FileSelectedMsg) UpdateResult {
	workflow, ok := c.Workflows[msg.WorkflowId]
	if !ok || page.WorkflowId != msg.WorkflowId || page.Missing != MissingFilePath || msg.Path == "" {
		return UpdateResult{}
	}

	workflow.Request.AbsPath = msg.Path
	return c.advanceSendWorkflow(page, workflow)
}

func (c *Model) handlePeerSelected(page *PageState, msg PeerSelectedMsg) UpdateResult {
	workflow, ok := c.Workflows[msg.WorkflowId]
	if !ok || page.WorkflowId != msg.WorkflowId || msg.PeerID == "" || msg.PeerAddr == "" {
		return UpdateResult{}
	}

	missing := NextMissingSendField(workflow.Request)
	if (missing != MissingPeerID && missing != MissingPeerAddr) || page.Missing != missing {
		return UpdateResult{}
	}

	// The recipient page must respect any peer field supplied in the command.
	if (workflow.Request.PeerId != "" && workflow.Request.PeerId != msg.PeerID) ||
		(workflow.Request.PeerAddr != "" && workflow.Request.PeerAddr != msg.PeerAddr) {
		return UpdateResult{}
	}

	workflow.Request.PeerId = msg.PeerID
	workflow.Request.PeerAddr = msg.PeerAddr
	return c.advanceSendWorkflow(page, workflow)
}

func (c *Model) handleSendResult(page *PageState, msg SendResultMsg) UpdateResult {
	workflow, ok := c.Workflows[msg.WorkflowId]
	if !ok || workflow.TransferID != "" || NextMissingSendField(workflow.Request) != "" {
		return UpdateResult{}
	}

	if msg.Err != nil {
		delete(c.Workflows, workflow.ID)
		if !workflow.CancelRequested {
			if page.WorkflowId == workflow.ID {
				*page = PageState{}
				return UpdateResult{Err: msg.Err, Focus: FocusCommand}
			}
			return UpdateResult{Err: msg.Err}
		}
		return UpdateResult{}
	}

	workflow.TransferID = msg.ID
	if workflow.CancelRequested {
		return UpdateResult{Command: CancelSend(workflow, c.Cancel)}
	}
	return UpdateResult{}
}
