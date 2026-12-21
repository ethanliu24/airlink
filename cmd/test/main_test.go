package main

import (
	"airlink/internal/documents"
	"airlink/internal/metadata"
	"airlink/internal/node"
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHarnessLoggerFormatsAndFilters(t *testing.T) {
	var output bytes.Buffer
	logger, err := newHarnessLogger(&output, "debug", "json")
	require.NoError(t, err)
	logger.Debug("debug detail", "component", "node", "op", "test")

	var record map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &record))
	require.Equal(t, "DEBUG", record["level"])
	require.Equal(t, "node", record["component"])
	require.Equal(t, "test", record["op"])

	output.Reset()
	logger, err = newHarnessLogger(&output, "info", "text")
	require.NoError(t, err)
	logger.Debug("debug detail")
	logger.Info("started")
	require.NotContains(t, output.String(), "debug detail")
	require.Contains(t, output.String(), "level=INFO")
	require.Contains(t, output.String(), "msg=started")

	output.Reset()
	logger, err = newHarnessLogger(&output, "off", "json")
	require.NoError(t, err)
	logger.Error("discarded")
	require.Empty(t, output.String())

	_, err = newHarnessLogger(&output, "verbose", "text")
	require.ErrorContains(t, err, "--log-level")
	_, err = newHarnessLogger(&output, "info", "xml")
	require.ErrorContains(t, err, "--log-format")
}

func TestNodeSetupErrorUsesSafeBindGuidance(t *testing.T) {
	var output bytes.Buffer
	err := fmt.Errorf("bind UDP socket: %w", &net.OpError{
		Op:  "listen",
		Net: "udp",
		Err: fmt.Errorf("private path and address"),
	})
	writeNodeSetupError(&output, err)

	require.Contains(t, output.String(), "Could not bind the local UDP port")
	require.NotContains(t, output.String(), "private path and address")
}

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
			_, _, err := node.LoadOrCreateIdentityIn(dir, documents.KeyStoreFile)
			require.NoError(t, err)
			require.NoError(t, os.Remove(filepath.Join(dir, tc.missing)))

			if tc.missing == metadata.PrivateKeyDocumentName {
				_, err = node.NewP2PNode(node.NodeOptions{
					IP:         LOCAL_IP,
					ProfileDir: dir,
					KeyStore:   documents.KeyStoreFile,
					Logger:     slog.New(slog.DiscardHandler),
				})
				require.Error(t, err)
				err = fmt.Errorf("node creation failed: %w", err)
			} else {
				err = checkIdentity(dir, documents.KeyStoreFile)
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

func TestNodeSetupErrorUsesSafeAddressGuidance(t *testing.T) {
	var output bytes.Buffer
	err := fmt.Errorf("resolve local UDP address: %w", &net.AddrError{Err: "invalid port", Addr: "private address"})
	writeNodeSetupError(&output, err)
	require.Contains(t, output.String(), "Could not resolve the local UDP address")
	require.NotContains(t, output.String(), "private address")
}
