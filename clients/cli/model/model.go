package model

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/sections"
	"airlink/clients/cli/workflows"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/discovery"
	"airlink/internal/node"
	engineTransfer "airlink/internal/transfer"
	"os"

	"github.com/charmbracelet/x/term"
)

type layoutSection int

const (
	commandSection layoutSection = iota
	pageSection
	profileSection
	transfersSection
	notificationsSection
)

type Model struct {
	node         *node.P2PNode
	peerSnapshot func() []discovery.PeerRecord
	cancelSend   func(engineTransfer.TransferId) error

	sendWorkflows map[workflows.WorkflowId]*transfer.SendWorkflow

	width          int
	height         int
	focusedSection layoutSection

	// section states
	pageSecState          *sections.PageState
	commandSecState       *sections.CommandState
	transfersSecState     *sections.TransfersState
	notificationsSecState *sections.NotificationsState
	profileSecState       *sections.ProfileState
}

func InitialModel(node *node.P2PNode) (*Model, error) {
	width, height, err := term.GetSize(os.Stdout.Fd())
	if err != nil {
		return nil, err
	}

	commandInput := components.NewInput(&components.InputOptions{
		Placeholder:   "",
		VirtualCursor: true,
		CharLimit:     0,
	})

	return &Model{
		node:         node,
		peerSnapshot: node.GetPeers,
		cancelSend:   node.CancelSend,

		width:          width,
		height:         height,
		focusedSection: commandSection,

		commandSecState: &sections.CommandState{
			Input: commandInput,
		},
		pageSecState:          &sections.PageState{},
		transfersSecState:     &sections.TransfersState{},
		notificationsSecState: &sections.NotificationsState{},
		profileSecState:       &sections.ProfileState{},
	}, nil
}
