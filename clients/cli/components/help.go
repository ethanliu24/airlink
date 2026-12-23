package components

import (
	"airlink/clients/cli/views/theme"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
)

// ViewHelp renders compact, muted keyboard hints with dot separators.
func ViewHelp(width int, bindings ...key.Binding) string {
	if width <= 0 {
		return ""
	}
	view := help.New()
	view.Styles.ShortKey = view.Styles.ShortKey.Foreground(lipgloss.Color(theme.HelpKeyColor))
	view.Styles.ShortDesc = view.Styles.ShortDesc.Foreground(lipgloss.Color(theme.HelpDescriptionColor))
	view.Styles.ShortSeparator = view.Styles.ShortSeparator.Foreground(lipgloss.Color(theme.HelpSeparatorColor))
	view.Styles.Ellipsis = view.Styles.Ellipsis.Foreground(lipgloss.Color(theme.HelpSeparatorColor))
	view.SetWidth(width)
	return view.ShortHelpView(bindings)
}
