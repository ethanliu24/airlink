package pages

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/workflows/transfer"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestViewTransfers(t *testing.T) {
	for _, tt := range []struct {
		missing transfer.MissingSendField
		want    string
	}{
		{"", "Transfers"},
		{transfer.MissingFilePath, "Send / Choose a file"},
		{transfer.MissingPeerID, "Send / Choose a recipient"},
		{transfer.MissingPeerAddr, "Send / Choose a recipient"},
	} {
		if got := ViewTransfers(&TransfersState{Missing: tt.missing}, 54, 10); got != tt.want {
			t.Errorf("ViewTransfers(%q) = %q, want %q", tt.missing, got, tt.want)
		}
	}
}

func TestRecipientPageGroupsHelpAtBottom(t *testing.T) {
	state := &TransfersState{
		Missing:       transfer.MissingPeerID,
		SelectedFile:  "/report.pdf",
		PeerDiscovery: components.NewPeerDiscovery("", ""),
	}
	const height = 12
	lines := strings.Split(ansi.Strip(ViewTransfers(state, 54, height)), "\n")
	if len(lines) != height || lines[1] != "File: report.pdf" || lines[height-1] != "↑↓ pick • enter send • backspace back • ctrl+x cancel" {
		t.Fatalf("expected file summary and grouped footer controls: %q", lines)
	}
}
