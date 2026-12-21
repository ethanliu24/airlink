package sections

import (
	"airlink/clients/cli/components"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	sectionPaddingX = 1
)

type CommandState struct {
	Input *components.Input
}

func CommandSectionKeybinding(state *CommandState, msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	cmd = state.Input.Update(msg)
	return cmd
}

func ViewCommand(state *CommandState, width, maxHeight int) (string, *tea.Cursor) {
	style := lipgloss.NewStyle().
		Padding(0, sectionPaddingX)

	contents, cursor := state.Input.WrappedView(width-style.GetHorizontalPadding(), maxHeight)
	if cursor != nil {
		cursor.Position.X += sectionPaddingX
	}

	return style.Render(contents), cursor
}
