package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/pages"
	"airlink/clients/cli/sections"
	"airlink/clients/cli/workflows"
	"airlink/clients/cli/workflows/transfer"

	tea "charm.land/bubbletea/v2"
)

func (m *Model) startSendWorkflow(request commands.TransferSendMsg) tea.Cmd {
	workflow := &transfer.SendWorkflow{
		ID:      workflows.NewWorkflowId(),
		Request: request,
		Status:  transfer.SendDraft,
	}

	if m.sendWorkflows == nil {
		m.sendWorkflows = make(map[workflows.WorkflowId]*transfer.SendWorkflow)
	}

	m.sendWorkflows[workflow.ID] = workflow
	return m.advanceSendWorkflow(workflow)
}

func (m *Model) advanceSendWorkflow(workflow *transfer.SendWorkflow) tea.Cmd {
	workflow.Missing = transfer.NextMissingSendField(workflow.Request)
	if workflow.Missing != "" {
		return m.showSendStep(workflow, workflow.Missing)
	}

	var focusCmd tea.Cmd
	if m.pageSecState.Transfers.WorkflowId == workflow.ID {
		m.pageSecState.Transfers = pages.TransfersState{}
		if m.focusedSection == pageSection {
			focusCmd = m.focusCommand()
		}
	}

	workflow.Status = transfer.SendStarting
	WorkflowId := workflow.ID
	request := workflow.Request
	n := m.node

	sendCmd := func() tea.Msg {
		id, err := transfer.Send(n, request)
		return transfer.SendResultMsg{WorkflowId: WorkflowId, ID: id, Err: err}
	}
	return tea.Batch(sendCmd, focusCmd)
}

func (m *Model) showSendStep(workflow *transfer.SendWorkflow, step transfer.MissingSendField) tea.Cmd {
	m.pageSecState.ActiveTab = sections.TransfersTab
	m.pageSecState.Transfers = pages.TransfersState{
		WorkflowId:   workflow.ID,
		Missing:      step,
		SelectedFile: workflow.Request.AbsPath,
	}
	m.focusTransferPage()
	if step == transfer.MissingFilePath {
		picker := components.NewFilePicker()
		m.pageSecState.Transfers.FilePicker = picker
		if workflow.Request.AbsPath != "" {
			return picker.InitAtFile(workflow.Request.AbsPath)
		}
		return picker.Init()
	}

	picker := components.NewPeerDiscovery(workflow.Request.PeerId, workflow.Request.PeerAddr)
	m.pageSecState.Transfers.PeerDiscovery = picker
	return m.refreshPeerDiscovery(picker)
}

func (m *Model) backToFilePicker() tea.Cmd {
	page := m.pageSecState.Transfers
	workflow, ok := m.sendWorkflows[page.WorkflowId]
	if !ok || workflow.Status != transfer.SendDraft || page.PeerDiscovery == nil {
		return nil
	}
	return m.showSendStep(workflow, transfer.MissingFilePath)
}

func (m *Model) handleFileSelected(msg pages.FileSelectedMsg) tea.Cmd {
	workflow, ok := m.sendWorkflows[msg.WorkflowId]
	if !ok || m.pageSecState.Transfers.WorkflowId != msg.WorkflowId || workflow.Status != transfer.SendDraft || m.pageSecState.Transfers.Missing != transfer.MissingFilePath || msg.Path == "" {
		return nil
	}

	workflow.Request.AbsPath = msg.Path
	return m.advanceSendWorkflow(workflow)
}

func (m *Model) handlePeerSelected(msg pages.PeerSelectedMsg) tea.Cmd {
	workflow, ok := m.sendWorkflows[msg.WorkflowId]
	if !ok || m.pageSecState.Transfers.WorkflowId != msg.WorkflowId || workflow.Status != transfer.SendDraft || msg.PeerID == "" || msg.PeerAddr == "" {
		return nil
	}

	if (workflow.Missing != transfer.MissingPeerID && workflow.Missing != transfer.MissingPeerAddr) || m.pageSecState.Transfers.Missing != workflow.Missing {
		return nil
	}

	// The recipient page must respect any peer field supplied in the command.
	if (workflow.Request.PeerId != "" && workflow.Request.PeerId != msg.PeerID) ||
		(workflow.Request.PeerAddr != "" && workflow.Request.PeerAddr != msg.PeerAddr) {
		return nil
	}

	workflow.Request.PeerId = msg.PeerID
	workflow.Request.PeerAddr = msg.PeerAddr
	return m.advanceSendWorkflow(workflow)
}

func (m *Model) handleSendResult(msg transfer.SendResultMsg) {
	workflow, ok := m.sendWorkflows[msg.WorkflowId]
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
