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
	doc, err := OpenSettingsDocument(dir)
	require.NoError(t, err)
	require.NoFileExists(t, path)

	settings, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, &SettingsDocument{
		AutoAcceptTrustedPeers:    true,
		DefaultDownloadLocation:   xdg.UserDirs.Download,
		DownloadToDefaultLocation: true,
		DuplicateFileAction:       file.WriteCommitRaise,
		VisibleOnNetwork:          true,
	}, settings)
	require.FileExists(t, path)
	require.NoFileExists(t, filepath.Join(dir, metadata.IdentityDocumentName))
	require.NoFileExists(t, filepath.Join(dir, metadata.TrustedPeersDocumentName))

	custom := &SettingsDocument{
		DefaultDownloadLocation: filepath.Join(dir, "downloads"),
		DuplicateFileAction:     file.WriteCommitReplace,
	}
	require.NoError(t, doc.Write(custom))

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

	reopened, err := OpenSettingsDocument(dir)
	require.NoError(t, err)
	got, err := reopened.Read()
	require.NoError(t, err)
	require.Equal(t, custom, got)
}

func TestValidateSettings(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	regularFile := filepath.Join(dir, "file.txt")
	require.NoError(t, os.WriteFile(regularFile, nil, 0600))

	for _, tc := range []struct {
		name            string
		useDefault      bool
		path            string
		duplicateAction file.WriterCommitMode
		wantError       string
	}{
		{name: "raise", useDefault: true, path: dir, duplicateAction: file.WriteCommitRaise},
		{name: "replace", useDefault: true, path: dir, duplicateAction: file.WriteCommitReplace},
		{name: "abort", useDefault: true, path: dir, duplicateAction: file.WriteCommitAbort},
		{name: "missing directory", useDefault: true, path: missing, duplicateAction: file.WriteCommitRaise},
		{name: "filesystem check deferred", useDefault: true, path: regularFile, duplicateAction: file.WriteCommitRaise},
		{name: "relative default", useDefault: true, path: "downloads", duplicateAction: file.WriteCommitRaise, wantError: "default download path must be absolute"},
		{name: "empty default", useDefault: true, duplicateAction: file.WriteCommitRaise, wantError: "default download path must be absolute"},
		{name: "disabled with relative default", path: "downloads", duplicateAction: file.WriteCommitRaise},
		{name: "disabled with empty default", duplicateAction: file.WriteCommitRaise},
		{name: "unknown duplicate action", useDefault: true, path: dir, duplicateAction: "unknown", wantError: "duplicate file action"},
		{name: "empty duplicate action", wantError: "duplicate file action"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateSettings(&SettingsDocument{
				DownloadToDefaultLocation: tc.useDefault,
				DefaultDownloadLocation:   tc.path,
				DuplicateFileAction:       tc.duplicateAction,
			})
			if tc.wantError != "" {
				require.ErrorContains(t, err, tc.wantError)
				return
			}
			require.NoError(t, err)
		})
	}
}
