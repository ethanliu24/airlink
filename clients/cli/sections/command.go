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
			curCmd := state.Input.Value()
			state.Input.Clear()
			eventMsg, err := commands.Parse(curCmd)
			if errors.Is(err, commands.InvalidCommandErr) || errors.Is(err, commands.FlagParseErr) {
				state.Error = err.Error()
				return nil
			}

			state.Error = ""

			// TODO emit to notification if there's an err and it shouldn't be displayed here
			// if err != nil {
			// 	return func() tea.Msg { return e.g. NotificationErrorMsg{Err: err} }
			// }

			state.Input.Clear()
			if eventMsg == nil {
				return nil
			}

			return func() tea.Msg { return eventMsg }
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
