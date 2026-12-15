package node

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"airlink/internal/metadata"

	"github.com/stretchr/testify/require"
)

func TestOpenDocuments(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("home", dir)
	t.Setenv("AIRLINK_KEY_STORE", "file")
	configDir, err := os.UserConfigDir()
	require.NoError(t, err)
	path := filepath.Join(configDir, metadata.StorageDirectoryName, metadata.IdentityDocumentName)

	docs, err := openDocuments()
	require.NoError(t, err)
	require.NotNil(t, docs.identity)
	require.IsType(t, &pemStore{}, docs.privateKey)
	_, err = docs.identity.Read()
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoFileExists(t, path)

	profile := IdentityDocument{
		NodeId:      "0190a1b2-c3d4-7e5f-8a9b-0123456789ab",
		DisplayName: "Laptop",
		CreatedAt:   time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	}
	require.NoError(t, docs.identity.Write(&profile))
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

	reopened, err := openDocuments()
	require.NoError(t, err)
	got, err := reopened.identity.Read()
	require.NoError(t, err)
	require.Equal(t, &profile, got)
}

func TestOpenDocumentsRejectsUnknownKeyStore(t *testing.T) {
	t.Setenv("AIRLINK_KEY_STORE", "unknown")
	docs, err := openDocuments()
	require.ErrorContains(t, err, "AIRLINK_KEY_STORE")
	require.Nil(t, docs)
}

func TestOpenDocumentsWithoutConfigDir(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("AppData", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("home", "")

	docs, err := openDocuments()
	require.Error(t, err)
	require.Nil(t, docs)
}
