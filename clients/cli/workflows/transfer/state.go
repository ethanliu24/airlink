package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/workflows"
	"airlink/internal/discovery"
	"airlink/internal/metadata"
	"airlink/internal/node"
	engineTransfer "airlink/internal/transfer"
)

type Model struct {
	Node         *node.P2PNode
	PeerSnapshot func() []discovery.PeerRecord
	Cancel       func(engineTransfer.TransferId) error
	Workflows    map[workflows.WorkflowId]*SendWorkflow
}

type SendWorkflow struct {
	ID              workflows.WorkflowId
	Request         commands.TransferSendMsg
	TransferID      engineTransfer.TransferId
	CancelRequested bool
}

type PageState struct {
	WorkflowId    workflows.WorkflowId
	Missing       MissingSendField // Displayed step; may be file selection during reselecting.
	SelectedFile  string
	FilePicker    *components.FilePicker
	PeerDiscovery *components.PeerDiscovery
}

type FileSelectedMsg struct {
	WorkflowId workflows.WorkflowId
	Path       string
}

type PeerSelectedMsg struct {
	WorkflowId workflows.WorkflowId
	PeerID     metadata.PeerId
	PeerAddr   string
}
