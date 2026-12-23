package app

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/views/sections"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/node"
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
	transferWorkflow transfer.Model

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
		transferWorkflow: transfer.Model{
			Node:         node,
			PeerSnapshot: node.GetPeers,
			Cancel:       node.CancelSend,
		},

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
