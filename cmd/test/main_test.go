package main

import (
	"airlink/internal/metadata"
	"airlink/internal/node"
	"bytes"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteIdentityRecovery(t *testing.T) {
	for _, tc := range []struct {
		name    string
		missing string
		want    []string
	}{
		{
			name:    "missing private key during construction",
			missing: metadata.PrivateKeyDocumentName,
			want:    []string{`missing from the "file" backend`, "Check AIRLINK_KEY_STORE and any --identity override", "restore the original private key"},
		},
		{
			name:    "missing profile during identity check",
			missing: metadata.IdentityDocumentName,
			want:    []string{"The node profile is missing", "Restore identity.json from a backup"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			_, _, err := node.LoadOrCreateIdentityIn(dir, "file")
			require.NoError(t, err)
			require.NoError(t, os.Remove(filepath.Join(dir, tc.missing)))

			if tc.missing == metadata.PrivateKeyDocumentName {
				_, err = node.NewP2PNodeWithOptions(&net.UDPAddr{}, node.NodeOptions{
					ProfileDir: dir,
					KeyStore:   "file",
					Logger:     slog.New(slog.DiscardHandler),
				})
				require.Error(t, err)
				err = fmt.Errorf("node creation failed: %w", err)
			} else {
				err = checkIdentity(dir, "file")
				require.Error(t, err)
			}

			var output bytes.Buffer
			require.True(t, writeIdentityRecovery(&output, err))
			for _, want := range tc.want {
				require.Contains(t, output.String(), want)
			}

			require.Contains(t, output.String(), "run the command again")
			require.Contains(t, output.String(), "peers will need to trust this device again")
			require.NotContains(t, output.String(), dir)
			require.NotContains(t, output.String(), err.Error())
		})
	}

	var output bytes.Buffer
	require.False(t, writeIdentityRecovery(&output, os.ErrPermission))
	require.Empty(t, output.String())
}
