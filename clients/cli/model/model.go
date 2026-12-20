package model

import (
	"airlink/clients/cli/sections"
	"os"

	"github.com/charmbracelet/x/term"
)

type Model struct {
	width  int
	height int

	// section states
	pageSecState          sections.PageState
	commandSecState       sections.CommandState
	transfersSecState     sections.TransfersState
	notificationsSecState sections.NotificationsState
	profileSecState       sections.ProfileState
}

func InitialModel() (*Model, error) {
	width, height, err := term.GetSize(os.Stdout.Fd())
	if err != nil {
		return nil, err
	}

	return &Model{
		width:  width,
		height: height,

		pageSecState:          sections.PageState{},
		commandSecState:       sections.CommandState{},
		transfersSecState:     sections.TransfersState{},
		notificationsSecState: sections.NotificationsState{},
		profileSecState:       sections.ProfileState{},
	}, nil
}
