package node

import (
	"airlink/internal/documents"
	"airlink/internal/file"
	"errors"
	"net"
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
