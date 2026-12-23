package views

import (
	"airlink/clients/cli/views/sections"

	"charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Cursor

func setupCursor(cursor *tea.Cursor, style lipgloss.Style, top int, content string) *tea.Cursor {
	if cursor == nil {
		return nil
	}

	contentHeight := style.GetHeight() - style.GetVerticalFrameSize()
	verticalOffset := max(0, contentHeight-lipgloss.Height(content)) / 2
	cursor.Position.X += style.GetBorderLeftSize() + style.GetPaddingLeft()
	cursor.Position.Y += top + style.GetBorderTopSize() + style.GetPaddingTop() + verticalOffset
	return cursor
}

// Layout

const (
	minTerminalWidth  = 80
	minTerminalHeight = 24
)

var sectionBorder lipgloss.Border = lipgloss.Border{
	Top:         "─",
	Bottom:      "─",
	Left:        "│",
	Right:       "│",
	TopLeft:     "╭",
	TopRight:    "╮",
	BottomLeft:  "╰",
	BottomRight: "╯",
}

type layoutPlan struct {
	totalWidth     int
	totalHeight    int
	verticalSplits []gridVSplit
}

type splitSize struct {
	weight float64
	fixed  int
	min    int
}

type gridVSplit struct {
	size             splitSize
	horizontalSplits []gridHSplit
}

type gridHSplit struct {
	size  splitSize
	style *lipgloss.Style
}

func (p layoutPlan) apply(cb func(style *lipgloss.Style, width int, height int)) {
	rowSizes := make([]splitSize, len(p.verticalSplits))
	for i, row := range p.verticalSplits {
		rowSizes[i] = row.size
	}

	rows := split(p.totalHeight, rowSizes...)
	for i, row := range p.verticalSplits {
		colSizes := make([]splitSize, len(row.horizontalSplits))
		for j, col := range row.horizontalSplits {
			colSizes[j] = col.size
		}

		cols := split(p.totalWidth, colSizes...)
		for j, col := range row.horizontalSplits {
			cb(col.style, cols[j], rows[i])
		}
	}
}

// split reserves fixed dimensions first, then distributes the remaining space
// among weighted dimensions, respecting their minimum sizes where possible.
func split(total int, sizes ...splitSize) []int {
	out := make([]int, len(sizes))
	remaining := max(0, total)
	remainingWeight := 0.0
	remainingMin := 0
	lastWeighted := -1

	for i, size := range sizes {
		if size.fixed > 0 {
			out[i] = min(size.fixed, remaining)
			remaining -= out[i]
			continue
		}

		if size.weight > 0 {
			remainingWeight += size.weight
			remainingMin += size.min
			lastWeighted = i
		}
	}

	for i, size := range sizes {
		if size.fixed > 0 || size.weight <= 0 {
			continue
		}

		remainingMin -= size.min
		share := remaining
		if i != lastWeighted {
			share = int(float64(remaining) * size.weight / remainingWeight)
		}

		out[i] = min(max(size.min, share), max(0, remaining-remainingMin))
		remaining -= out[i]
		remainingWeight -= size.weight
	}

	return out
}

type LayoutState struct {
	Width, Height  int
	CommandFocused bool
	Profile        *sections.ProfileState
	Transfers      *sections.TransfersState
	Notifications  *sections.NotificationsState
	Page           *sections.PageState
	Command        *sections.CommandState
}

func RenderLayout(state LayoutState) (string, *tea.Cursor) {
	if state.Width <= 0 || state.Height <= 0 {
		return "", nil
	}

	if state.Width < minTerminalWidth || state.Height < minTerminalHeight {
		return lipgloss.NewStyle().
			Width(state.Width).
			MaxWidth(state.Width).
			MaxHeight(state.Height).
			Render("Terminal too small. Resize to at least 80 x 24."), nil
	}

	profile := sections.ViewProfile(state.Profile)
	transfers := sections.ViewTransfers(state.Transfers)
	notifications := sections.ViewNotification(state.Notifications)

	panelStyle := lipgloss.NewStyle().Border(sectionBorder)
	profileStyle := panelStyle
	transfersStyle := panelStyle
	pageStyle := panelStyle
	notificationsStyle := panelStyle
	commandStyle := panelStyle.AlignVertical(lipgloss.Center)

	const topMinHeight, pageMinHeight = 6, 6 // leave room for the top row and the page's tabs, padding and content.
	commandWidth := state.Width - commandStyle.GetHorizontalFrameSize()
	maxCommandHeight := state.Height - topMinHeight - pageMinHeight - commandStyle.GetVerticalFrameSize()
	command, commandCursor := sections.ViewCommand(state.Command, commandWidth, maxCommandHeight)
	commandHeight := lipgloss.Height(command) + commandStyle.GetVerticalFrameSize()

	plan := layoutPlan{
		totalWidth:  state.Width,
		totalHeight: state.Height,
		verticalSplits: []gridVSplit{
			{
				size: splitSize{weight: 0.18, min: topMinHeight},
				horizontalSplits: []gridHSplit{
					{size: splitSize{fixed: 24}, style: &profileStyle},
					{size: splitSize{weight: 1}, style: &transfersStyle},
				},
			},
			{
				size: splitSize{weight: 0.82, min: pageMinHeight},
				horizontalSplits: []gridHSplit{
					{size: splitSize{weight: 0.75}, style: &pageStyle},
					{size: splitSize{weight: 0.25}, style: &notificationsStyle},
				},
			},
			{
				size: splitSize{fixed: commandHeight},
				horizontalSplits: []gridHSplit{
					{size: splitSize{weight: 1}, style: &commandStyle},
				},
			},
		},
	}

	plan.apply(func(style *lipgloss.Style, w int, h int) {
		*style = style.
			Width(w).
			Height(h)
	})
	page := sections.ViewPage(state.Page,
		pageStyle.GetWidth()-pageStyle.GetHorizontalFrameSize(),
		pageStyle.GetHeight()-pageStyle.GetVerticalFrameSize(),
	)

	top := lipgloss.JoinHorizontal(
		lipgloss.Left,
		profileStyle.Render(profile),
		transfersStyle.Render(transfers),
	)

	middle := lipgloss.JoinHorizontal(
		lipgloss.Right,
		pageStyle.Render(page),
		notificationsStyle.Render(notifications),
	)

	bottom := commandStyle.Render(command)

	layout := lipgloss.JoinVertical(
		lipgloss.Center,
		top,
		middle,
		bottom,
	)

	commandTop := lipgloss.Height(top) + lipgloss.Height(middle)
	if !state.CommandFocused {
		return layout, nil
	}
	return layout, setupCursor(commandCursor, commandStyle, commandTop, command)
}
