package documents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"airlink/internal/file"
	"airlink/internal/metadata"

	"github.com/adrg/xdg"
	"github.com/stretchr/testify/require"
)

func TestSettingsDocumentRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, metadata.SettingsDocumentName)
	docs, err := OpenDocumentsIn(dir, "file")
	require.NoError(t, err)
	require.NoFileExists(t, path)

	settings, err := docs.Settings.Read()
	require.NoError(t, err)
	require.Equal(t, &SettingsDocument{
		AutoAcceptTrustedPeers:    true,
		DefaultDownloadLocation:   xdg.UserDirs.Download,
		DownloadToDefaultLocation: true,
		DuplicateFileAction:       file.WriteCommitRaise,
		VisibleOnNetwork:          true,
	}, settings)
	require.FileExists(t, path)
	require.False(t, docs.Profile.Exists())
	require.False(t, docs.TrustedPeers.Exists())

	custom := &SettingsDocument{
		DefaultDownloadLocation: filepath.Join(dir, "downloads"),
		DuplicateFileAction:     file.WriteCommitReplace,
	}
	require.NoError(t, docs.Settings.Write(custom))

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var stored map[string]any
	require.NoError(t, json.Unmarshal(raw, &stored))
	require.Equal(t, map[string]any{
		"version": float64(metadata.SettingsDocumentVersion),
		"data": map[string]any{
			"auto_accept_trusted_peers":    false,
			"default_download_location":    custom.DefaultDownloadLocation,
			"download_to_default_location": false,
			"duplicate_file_action":        string(file.WriteCommitReplace),
			"visible_on_network":           false,
		},
	}, stored)

	reopened, err := OpenDocumentsIn(dir, "file")
	require.NoError(t, err)
	got, err := reopened.Settings.Read()
	require.NoError(t, err)
	require.Equal(t, custom, got)
}
