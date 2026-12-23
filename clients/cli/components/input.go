package components

import (
	"airlink/clients/cli/views/theme"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type Input struct {
	ti textinput.Model
}

type InputOptions struct {
	Placeholder   string
	VirtualCursor bool
	CharLimit     int // if <= 0, then infinite
}

func (i *Input) Update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	i.ti, cmd = i.ti.Update(msg)

	return cmd
}

func (i *Input) View() string {
	return i.ti.View()
}

func (i *Input) Value() string {
	return i.ti.Value()
}

func (i *Input) Clear() {
	i.ti.Reset()
}

func (i *Input) WrappedView(width, maxHeight int) (string, *tea.Cursor) {
	lines := strings.Split(ansi.Hardwrap(i.View(), width, true), "\n")

	// Include the character under the cursor when locating its wrapped row.
	value := []rune(i.ti.Value())
	pos := i.ti.Position()
	character := " "
	if pos < len(value) {
		character = string(value[pos])
	}
	prefix := i.ti.Prompt + string(value[:pos]) + character
	cursorLines := strings.Split(ansi.Hardwrap(prefix, width, true), "\n")
	cursorRow := len(cursorLines) - 1
	cursorColumn := ansi.StringWidth(cursorLines[cursorRow]) - ansi.StringWidth(character)

	first := max(0, cursorRow-maxHeight+1)
	last := min(len(lines), first+maxHeight)
	cursor := i.Cursor()
	if cursor != nil {
		cursor.Position.X = cursorColumn
		cursor.Position.Y = cursorRow - first
	}
	return strings.Join(lines[first:last], "\n"), cursor
}

func (i *Input) VirtualCursor() bool {
	return i.ti.VirtualCursor()
}

func (i *Input) Cursor() *tea.Cursor {
	return i.ti.Cursor()
}

func (i *Input) Focus() tea.Cmd {
	return i.ti.Focus()
}

func (i *Input) Blur() {
	i.ti.Blur()
}

func NewInput(options *InputOptions) *Input {
	ti := newTextInput()
	ti.Placeholder = options.Placeholder
	ti.SetVirtualCursor(options.VirtualCursor)

	if options.CharLimit > 0 {
		ti.CharLimit = options.CharLimit
	}

	return &Input{ti: ti}
}

func newTextInput() textinput.Model {
	input := textinput.New()
	styles := input.Styles()
	for _, state := range []*textinput.StyleState{&styles.Focused, &styles.Blurred} {
		state.Prompt = state.Prompt.Foreground(lipgloss.Color(theme.InputPromptColor))
		state.Placeholder = state.Placeholder.Foreground(lipgloss.Color(theme.InputPlaceholderColor))
		state.Suggestion = state.Suggestion.Foreground(lipgloss.Color(theme.InputSuggestionColor))
	}
	styles.Blurred.Text = styles.Blurred.Text.Foreground(lipgloss.Color(theme.InputBlurredTextColor))
	styles.Cursor.Color = lipgloss.Color(theme.InputCursorColor)
	input.SetStyles(styles)
	return input
}
