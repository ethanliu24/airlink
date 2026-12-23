package components

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestFilePickerBrowseAndSelect(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "Projects")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, "report.pdf")
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("notes"), 0600); err != nil {
		t.Fatal(err)
	}

	picker := NewFilePicker()
	picker.Update(picker.open(root)())
	view := ansi.Strip(picker.View(80, 10))
	if !strings.Contains(view, "Projects/") || strings.Index(view, "Projects/") > strings.Index(view, "notes.txt") {
		t.Fatalf("expected directories before files: %q", view)
	}

	picker.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	open := picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if open == nil {
		t.Fatal("expected directory opening command")
	}
	picker.Update(open())
	if picker.directory != folder {
		t.Fatalf("directory = %q, want %q", picker.directory, folder)
	}

	parent := picker.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	picker.Update(parent())
	if picker.directory != root {
		t.Fatalf("expected left arrow to return to %q", root)
	}
	picker.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	open = picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	picker.Update(open())
	picker.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	open = picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	selected := picker.Update(open())
	if selected == nil {
		t.Fatal("expected selection message")
	}
	msg, ok := selected().(FilePickerSelectedMsg)
	if !ok || msg.Picker != picker || msg.Path != path {
		t.Fatalf("selection = %+v, want %q", msg, path)
	}
}

func TestFilePickerJumpToPath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "Folder with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	picker := NewFilePicker()
	picker.Update(picker.open(root)())
	picker.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	if !picker.EditingPath() {
		t.Fatal("Tab should focus the path input")
	}
	picker.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	picker.Update(tea.PasteMsg{Content: dir})
	picker.Update(picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})())
	if picker.directory != dir || picker.EditingPath() {
		t.Fatalf("directory = %q, expected jump to %q and focus list", picker.directory, dir)
	}
	up := picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	picker.Update(up())
	if picker.directory != root {
		t.Fatalf("parent navigation returned %q, want %q", picker.directory, root)
	}
}

func TestFilePickerInvalidPathRetainsDirectory(t *testing.T) {
	root := t.TempDir()
	picker := NewFilePicker()
	picker.Update(picker.open(root)())
	picker.Update(picker.open("missing")())
	if picker.directory != root || picker.err == nil || !strings.Contains(picker.View(100, 8), "!") {
		t.Fatal("invalid path should display an error and preserve the current directory")
	}
}

func TestFilePickerViewFitsAvailableSpace(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b", "c", strings.Repeat("x", 100)} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	picker := NewFilePicker()
	picker.Update(picker.open(root)())
	picker.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	for _, size := range [][2]int{{25, 4}, {60, 10}, {10, 2}, {0, 0}} {
		view := picker.View(size[0], size[1])
		width, height := lipgloss.Size(view)
		if size[1] == 0 && view == "" {
			continue
		}
		if width > size[0] || height > size[1] {
			t.Errorf("view %dx%d exceeds available %dx%d", width, height, size[0], size[1])
		}
	}
	if !strings.Contains(ansi.Strip(picker.View(25, 4)), "> xxxx") {
		t.Error("selected file is not visible in the scrolled viewport")
	}
}

func TestFilePickerHelpStaysAtBottom(t *testing.T) {
	picker := NewFilePicker()
	picker.Update(picker.open(t.TempDir())())
	const height = 10
	lines := strings.Split(ansi.Strip(picker.View(60, height)), "\n")
	if len(lines) != height || lines[height-1] != "↑↓ browse • enter open/select • tab path • esc command" {
		t.Fatalf("expected browse help at the bottom: %q", lines)
	}
	if strings.TrimSpace(lines[height-2]) != "" {
		t.Fatal("expected space between the short directory list and the help line")
	}
	picker.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	lines = strings.Split(ansi.Strip(picker.View(60, height)), "\n")
	if len(lines) != height || lines[height-1] != "enter jump/select • tab list • esc list" {
		t.Fatalf("expected path editing help at the bottom: %q", lines)
	}
}
