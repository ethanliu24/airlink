package transfers

import (
	"airlink/clients/cli/workflows/transfer"
	"testing"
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
		if got := ViewTransfers(&transfer.PageState{Missing: tt.missing}, 54, 10); got != tt.want {
			t.Errorf("ViewTransfers(%q) = %q, want %q", tt.missing, got, tt.want)
		}
	}
}
