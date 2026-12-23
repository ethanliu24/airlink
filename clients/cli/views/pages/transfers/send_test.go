package transfers

import (
	"airlink/clients/cli/components"
	"airlink/clients/cli/workflows/transfer"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestRecipientPageGroupsHelpAtBottom(t *testing.T) {
	state := &transfer.PageState{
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
