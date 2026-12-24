package node

import (
	"airlink/internal/documents"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetSettings(t *testing.T) {
	t.Parallel()

	docs := testDocuments(t)
	node, err := newP2PNode(&net.UDPAddr{}, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
	require.NoError(t, err)
	t.Cleanup(node.Cleanup)

	require.False(t, docs.Settings.Exists())
	settings, err := node.GetSettings()
	require.NoError(t, err)
	require.Equal(t, docs.Settings.DefaultValue, settings)
	require.True(t, docs.Settings.Exists())

	settings.DuplicateFileAction = file.WriteCommitReplace
	stored, err := node.GetSettings()
	require.NoError(t, err)
	require.Equal(t, docs.Settings.DefaultValue, stored)
}

func TestUpdateSettings(t *testing.T) {
	t.Parallel()

	docs := testDocuments(t)
	node, err := newP2PNode(&net.UDPAddr{}, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
	require.NoError(t, err)
	t.Cleanup(node.Cleanup)

	wantErr := errors.New("update cancelled")
	rejectUpdate := func(settings *documents.SettingsDocument) error {
		settings.VisibleOnNetwork = false
		return wantErr
	}
	require.ErrorIs(t, node.UpdateSettings(rejectUpdate), wantErr)
	require.False(t, docs.Settings.Exists())

	require.NoError(t, node.UpdateSettings(func(settings *documents.SettingsDocument) error {
		settings.DuplicateFileAction = file.WriteCommitReplace
		return nil
	}))
	require.True(t, docs.Settings.Exists())
	require.NoError(t, node.UpdateSettings(func(settings *documents.SettingsDocument) error {
		settings.AutoAcceptTrustedPeers = false
		return nil
	}))
	require.ErrorIs(t, node.UpdateSettings(rejectUpdate), wantErr)

	want := *docs.Settings.DefaultValue
	want.DuplicateFileAction = file.WriteCommitReplace
	want.AutoAcceptTrustedPeers = false
	settings, err := node.GetSettings()
	require.NoError(t, err)
	require.Equal(t, &want, settings)
}

func TestOpenDocumentsRejectsUnknownKeyStore(t *testing.T) {
	docs, err := openDocuments("unknown")
	require.ErrorContains(t, err, "AIRLINK_KEY_STORE")
	require.Nil(t, docs)
}

func TestOpenDocumentsUsesConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("home", dir)
	configDir, err := os.UserConfigDir()
	require.NoError(t, err)
	path := filepath.Join(configDir, metadata.StorageDirectoryName)

	docs, err := openDocuments(documents.KeyStoreFile)
	require.NoError(t, err)
	require.NoDirExists(t, path)
	_, _, err = docs.LoadOrCreateIdentity()
	require.NoError(t, err)
	_, err = docs.Settings.Read()
	require.NoError(t, err)
	_, err = docs.TrustedPeers.Read()
	require.NoError(t, err)
	_, err = docs.TransferHistory.Read()
	require.NoError(t, err)

	require.FileExists(t, filepath.Join(path, metadata.IdentityDocumentName))
	require.FileExists(t, filepath.Join(path, metadata.PrivateKeyDocumentName))
	require.FileExists(t, filepath.Join(path, metadata.SettingsDocumentName))
	require.FileExists(t, filepath.Join(path, metadata.TrustedPeersDocumentName))
	require.FileExists(t, filepath.Join(path, metadata.TransferHistoryDocumentName))
}

func TestOpenDocumentsWithoutConfigDir(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("AppData", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("home", "")

	docs, err := openDocuments(documents.KeyStoreFile)
	require.Error(t, err)
	require.Nil(t, docs)
}

func testDocuments(t *testing.T) *store {
	t.Helper()
	return testDocumentsIn(t, t.TempDir())
}

func testDocumentsIn(t *testing.T, dir string) *store {
	t.Helper()
	docs, err := openDocumentsIn(dir, documents.KeyStoreFile)
	require.NoError(t, err)
	return docs
}
