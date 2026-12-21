package node

import (
	"airlink/internal/documents"
	"airlink/internal/metadata"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestForgetPeer(t *testing.T) {
	t.Parallel()

	const id = "0190a1b2-c3d4-7e5f-8a9b-0123456789ab"
	const otherID = "0190a1b2-c3d4-7e5f-8a9b-0123456789ac"

	openNode := func(t *testing.T, dir string) (*P2PNode, *store) {
		t.Helper()
		docs, err := openDocumentsIn(dir, documents.KeyStoreFile)
		require.NoError(t, err)
		return &P2PNode{trustedPeersDocument: docs.TrustedPeers}, docs
	}

	t.Run("removes every spelling of the peer ID", func(t *testing.T) {
		dir := t.TempDir()
		node, docs := openNode(t, dir)
		doc := docs.TrustedPeers
		other := documents.TrustedPeer{Fingerprint: "other key"}
		require.NoError(t, doc.Write(&documents.TrustedPeersDocument{Peers: map[metadata.PeerId]documents.TrustedPeer{
			id:                  {Fingerprint: "old key"},
			strings.ToUpper(id): {Fingerprint: "older key"},
			otherID:             other,
		}}))

		newKey := newTestPeerIdentity(t, id)
		trusted, err := documents.CheckPeerTrust(docs.TrustedPeers, newKey)
		require.ErrorContains(t, err, "fingerprint changed")
		require.False(t, trusted)

		removed, err := node.ForgetPeer(strings.ToUpper(id))
		require.NoError(t, err)
		require.True(t, removed)

		got, err := doc.Read()
		require.NoError(t, err)
		require.Equal(t, map[metadata.PeerId]documents.TrustedPeer{otherID: other}, got.Peers)
		trusted, err = documents.CheckPeerTrust(docs.TrustedPeers, newKey)
		require.NoError(t, err)
		require.False(t, trusted)
		require.NoFileExists(t, filepath.Join(dir, metadata.IdentityDocumentName))
		require.NoFileExists(t, filepath.Join(dir, metadata.PrivateKeyDocumentName))

		path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
		before, err := os.ReadFile(path)
		require.NoError(t, err)
		removed, err = node.ForgetPeer(id)
		require.NoError(t, err)
		require.False(t, removed)
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, before, after)
	})

	t.Run("missing file does not get created", func(t *testing.T) {
		dir := t.TempDir()
		node, _ := openNode(t, dir)
		removed, err := node.ForgetPeer(id)
		require.NoError(t, err)
		require.False(t, removed)
		require.NoFileExists(t, filepath.Join(dir, metadata.TrustedPeersDocumentName))
	})

	t.Run("preserves a corrupt document", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
		before := []byte("invalid JSON")
		require.NoError(t, os.WriteFile(path, before, 0600))
		node, _ := openNode(t, dir)
		removed, err := node.ForgetPeer(id)
		require.ErrorContains(t, err, "decode JSON document")
		require.False(t, removed)
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, before, after)
	})

	t.Run("rejects invalid peer IDs", func(t *testing.T) {
		dir := t.TempDir()
		node, _ := openNode(t, dir)
		removed, err := node.ForgetPeer("")
		require.ErrorContains(t, err, "invalid peer ID")
		require.False(t, removed)
		require.NoFileExists(t, filepath.Join(dir, metadata.TrustedPeersDocumentName))
	})
}
