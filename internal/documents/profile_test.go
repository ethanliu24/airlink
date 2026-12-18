package documents

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"airlink/internal/metadata"

	"github.com/stretchr/testify/require"
)

func TestProfileDocumentRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, metadata.IdentityDocumentName)

	doc, err := OpenProfileDocument(dir)
	require.NoError(t, err)
	require.NotNil(t, doc)
	_, err = doc.Read()
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoFileExists(t, path)

	profile := ProfileDocument{
		NodeId:      "0190a1b2-c3d4-7e5f-8a9b-0123456789ab",
		DisplayName: "Laptop",
		CreatedAt:   time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	}
	require.NoError(t, doc.Write(&profile))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"version": 1,
		"data": {
			"node_id": "0190a1b2-c3d4-7e5f-8a9b-0123456789ab",
			"display_name": "Laptop",
			"created_at": "2026-12-15T12:00:00Z"
		}
	}`, string(data))

	reopened, err := OpenProfileDocument(dir)
	require.NoError(t, err)
	got, err := reopened.Read()
	require.NoError(t, err)
	require.Equal(t, &profile, got)
}

func TestDisplayNameFromHostname(t *testing.T) {
	for _, tt := range []struct {
		hostname string
		want     string
	}{
		{"laptop", "laptop"},
		{"laptop.", "laptop"},
		{"laptop.local", "laptop"},
		{"laptop.local.", "laptop"},
		{"laptop.local.example.", "laptop.local.example"},
	} {
		t.Run(tt.hostname, func(t *testing.T) {
			got, err := displayNameFromHostname(tt.hostname)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDisplayNameFromHostnameRejectsEmptyName(t *testing.T) {
	for _, hostname := range []string{"", "  ", ".", ".local", ".local."} {
		name, err := displayNameFromHostname(hostname)
		require.Error(t, err, "hostname %q", hostname)
		require.Empty(t, name)
	}
}
