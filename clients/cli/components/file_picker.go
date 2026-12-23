package components

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type FilePickerSelectedMsg struct {
	Picker *FilePicker
	Path   string
}

type FilePickerLoadedMsg struct {
	picker  *FilePicker
	path    string
	entries []os.DirEntry
	isFile  bool
	err     error
}

type FilePicker struct {
	directory string
	entries   []os.DirEntry
	selected  int
	pathInput textinput.Model
	loading   bool
	err       error
}

func NewFilePicker() *FilePicker {
	input := textinput.New()
	input.Prompt = "Path: "
	input.Placeholder = "Enter a file or directory"
	input.SetVirtualCursor(true)

	return &FilePicker{pathInput: input}
}

func (p *FilePicker) Init() tea.Cmd {
	return p.open(".")
}

// open resolves a file or directory outside the Bubble Tea update loop.
func (p *FilePicker) open(path string) tea.Cmd {
	p.loading = true
	p.err = nil
	directory := p.directory

	return func() tea.Msg {
		result := FilePickerLoadedMsg{picker: p}
		result.path, result.err = resolvePickerPath(directory, path)
		if result.err != nil {
			return result
		}

		info, err := os.Stat(result.path)
		if err != nil {
			result.err = err
			return result
		}
		if info.Mode().IsRegular() {
			result.isFile = true
			return result
		}
		if !info.IsDir() {
			result.err = fmt.Errorf("path is not a regular file or directory")
			return result
		}

		result.entries, result.err = os.ReadDir(result.path)
		sort.SliceStable(result.entries, func(i, j int) bool {
			return result.entries[i].IsDir() && !result.entries[j].IsDir()
		})
		return result
	}
}

func resolvePickerPath(directory, path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("enter a file or directory path")
	}
	if path == "~" || strings.HasPrefix(path, "~/") || (os.PathSeparator != '/' && strings.HasPrefix(path, "~"+string(os.PathSeparator))) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = home + path[1:]
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(directory, path)
	}
	return filepath.Abs(path)
}

func (p *FilePicker) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case FilePickerLoadedMsg:
		if msg.picker != p {
			return nil
		}
		p.loading = false
		p.err = msg.err
		if msg.err != nil {
			return nil
		}
		if msg.isFile {
			return func() tea.Msg { return FilePickerSelectedMsg{Picker: p, Path: msg.path} }
		}
		p.directory = msg.path
		p.entries = msg.entries
		p.selected = 0
		p.pathInput.SetValue(msg.path)
		p.pathInput.CursorEnd()
		p.pathInput.Blur()
		return nil
	case tea.KeyPressMsg:
		if p.loading {
			return nil
		}
		switch msg.Keystroke() {
		case "tab":
			if p.pathInput.Focused() {
				p.pathInput.Blur()
				return nil
			}
			return p.pathInput.Focus()
		case "esc":
			if p.pathInput.Focused() {
				p.pathInput.SetValue(p.directory)
				p.pathInput.Blur()
				p.err = nil
			}
			return nil
		case "enter":
			if p.pathInput.Focused() {
				return p.open(p.pathInput.Value())
			}
			if p.selected == 0 {
				return p.open("..")
			}
			return p.open(filepath.Join(p.directory, p.entries[p.selected-1].Name()))
		}
		if !p.pathInput.Focused() {
			switch msg.Keystroke() {
			case "up":
				p.selected = max(0, p.selected-1)
			case "down":
				p.selected = min(len(p.entries), p.selected+1)
			case "home":
				p.selected = 0
			case "end":
				p.selected = len(p.entries)
			case "left", "backspace":
				return p.open("..")
			}
			return nil
		}
	}

	if p.pathInput.Focused() && !p.loading {
		var cmd tea.Cmd
		p.pathInput, cmd = p.pathInput.Update(msg)
		return cmd
	}
	return nil
}

func (p *FilePicker) EditingPath() bool {
	return p.pathInput.Focused()
}

func (p *FilePicker) Blur() {
	p.pathInput.Blur()
}

func (p *FilePicker) View(width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}

	path := p.pathInput
	path.SetWidth(max(1, width-ansi.StringWidth(path.Prompt)-1))
	// Recalculate the input's visible range after a resize.
	path.SetCursor(path.Position())
	lines := []string{path.View()}

	if p.loading {
		lines = append(lines, "Loading…")
	} else {
		if p.err != nil {
			lines = append(lines, "! "+safeTerminalText(p.err.Error()))
		}
		rows := max(0, height-len(lines)-1)
		first := max(0, p.selected-rows+1)
		for index := first; index <= len(p.entries) && index < first+rows; index++ {
			name := "../"
			if index > 0 {
				entry := p.entries[index-1]
				name = safeTerminalText(entry.Name())
				if entry.IsDir() {
					name += "/"
				}
			}
			prefix := "  "
			if index == p.selected {
				prefix = "> "
				name = lipgloss.NewStyle().Bold(true).Render(name)
			}
			lines = append(lines, prefix+name)
		}
	}
	if p.pathInput.Focused() {
		lines = append(lines, "Enter jump/select  Tab list  Esc list")
	} else {
		lines = append(lines, "↑↓ Browse  Enter open/select  Tab path  Esc command")
	}

	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines[:min(height, len(lines))], "\n")
}

func safeTerminalText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, value)
}
