package app

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/views/sections"
	"os"
	"testing"
)

func newTestModel(width, height int, virtualCursor bool) *Model {
	return &Model{
		width:                 width,
		height:                height,
		focusedSection:        commandSection,
		pageSecState:          &sections.PageState{},
		profileSecState:       &sections.ProfileState{},
		transfersSecState:     &sections.TransfersState{},
		notificationsSecState: &sections.NotificationsState{},
		commandSecState: &sections.CommandState{
			Input: components.NewInput(&components.InputOptions{VirtualCursor: virtualCursor}),
		},
	}
}

func TestInitialModelWithoutTerminal(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	originalStdout := os.Stdout
	os.Stdout = writer
	t.Cleanup(func() {
		os.Stdout = originalStdout
		reader.Close()
		writer.Close()
	})

	m, err := InitialModel(nil)
	if err == nil || m != nil {
		t.Fatalf("expected initialization without a terminal to fail, got model %v, error %v", m, err)
	}
}
