package sections

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"errors"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	sectionPaddingX = 1
)

type CommandState struct {
	Input *components.Input
	Error string
}

func CommandSectionKeybinding(state *CommandState, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "enter":
			event, err := commands.Parse(state.Input.Value())
			if errors.Is(err, commands.InvalidCommandErr) {
				state.Error = err.Error()
				return nil
			}

			state.Error = ""

			// TODO emit to notification if there's an err and its display is not handled
			// if err != nil {
			// 	return func() tea.Msg { return e.g. NotificationErrorMsg{Err: err} }
			// }

			state.Input.Clear()
			if event == nil {
				return nil
			}

			state.Error = ""
			return func() tea.Msg { return event }
		}
	}

	return state.Input.Update(msg)
}

func ViewCommand(state *CommandState, width, maxHeight int) (string, *tea.Cursor) {
	style := lipgloss.NewStyle().Padding(0, sectionPaddingX)

	contentWidth := width - style.GetHorizontalPadding()
	inputHeight := maxHeight
	if state.Error != "" {
		inputHeight--
	}

	contents, cursor := state.Input.WrappedView(contentWidth, inputHeight)
	if state.Error != "" {
		contents += "\n" + ansi.Truncate("! " + state.Error, contentWidth, "...")
	}

	if cursor != nil {
		cursor.Position.X += sectionPaddingX
	}

	return style.Render(contents), cursor
}
