package node

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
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
	configDir, err := os.UserConfigDir()
	require.NoError(t, err)
	path := filepath.Join(configDir, metadata.StorageDirectoryName, metadata.IdentityDocumentName)

	docs, err := openDocuments("file")
	require.NoError(t, err)
	require.NotNil(t, docs.profile)
	require.IsType(t, &pemStore{}, docs.privateKey)
	_, err = docs.profile.Read()
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoFileExists(t, path)

	profile := ProfileDocument{
		NodeId:      "0190a1b2-c3d4-7e5f-8a9b-0123456789ab",
		DisplayName: "Laptop",
		CreatedAt:   time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	}
	require.NoError(t, docs.profile.Write(&profile))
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

	reopened, err := openDocuments("file")
	require.NoError(t, err)
	got, err := reopened.profile.Read()
	require.NoError(t, err)
	require.Equal(t, &profile, got)
}

func TestTrustedPeersDocumentRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
	docs, err := openDocumentsIn(dir, "file")
	require.NoError(t, err)
	require.NotNil(t, docs.trustedPeers)
	require.NoFileExists(t, path)

	empty, err := docs.trustedPeers.Read()
	require.NoError(t, err)
	require.NotNil(t, empty.Peers)
	require.Empty(t, empty.Peers)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.JSONEq(t, `{"version":1,"data":{"peers":{}}}`, string(raw))
	require.False(t, docs.profile.Exists())
	require.NoFileExists(t, filepath.Join(dir, metadata.PrivateKeyDocumentName))

	const laptop = "0190a1b2-c3d4-7e5f-8a9b-0123456789ab"
	const desktop = "0190a1b2-c3d4-7e5f-8a9b-0123456789ac"
	first := TrustedPeer{
		Fingerprint: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TrustedAt:   time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	}
	second := TrustedPeer{
		Fingerprint: "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
		TrustedAt:   first.TrustedAt.Add(time.Hour),
	}
	require.NoError(t, docs.trustedPeers.Update(func(doc *TrustedPeersDocument) error {
		doc.Peers[laptop] = first
		return nil
	}))
	require.NoError(t, docs.trustedPeers.Update(func(doc *TrustedPeersDocument) error {
		doc.Peers[desktop] = second
		return nil
	}))

	reopened, err := openDocumentsIn(dir, "file")
	require.NoError(t, err)
	got, err := reopened.trustedPeers.Read()
	require.NoError(t, err)
	require.Equal(t, map[metadata.PeerId]TrustedPeer{laptop: first, desktop: second}, got.Peers)

	raw, err = os.ReadFile(path)
	require.NoError(t, err)
	require.JSONEq(t, `{
		"version": 1,
		"data": {
			"peers": {
				"0190a1b2-c3d4-7e5f-8a9b-0123456789ab": {
					"fingerprint": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
					"trusted_at": "2026-12-15T12:00:00Z"
				},
				"0190a1b2-c3d4-7e5f-8a9b-0123456789ac": {
					"fingerprint": "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
					"trusted_at": "2026-12-15T13:00:00Z"
				}
			}
		}
	}`, string(raw))
}

func TestTrustedPeersDocumentPreservesUnreadableData(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		raw     string
		wantErr string
	}{
		{"malformed JSON", `{"version":1,"data":`, "decode JSON document"},
		{"unsupported version", `{"version":2,"data":{"peers":{}}}`, "unsupported JSON document version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
			require.NoError(t, os.WriteFile(path, []byte(tc.raw), 0600))
			docs, err := openDocumentsIn(dir, "file")
			require.NoError(t, err)

			got, err := docs.trustedPeers.Read()
			require.ErrorContains(t, err, tc.wantErr)
			require.Nil(t, got)

			err = docs.trustedPeers.Update(func(*TrustedPeersDocument) error {
				t.Error("update callback ran for an unreadable trusted-peers document")
				return nil
			})
			require.ErrorContains(t, err, tc.wantErr)

			raw, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tc.raw, string(raw))
		})
	}
}

func TestCheckPeerTrust(t *testing.T) {
	t.Parallel()

	const id = "0190a1b2-c3d4-7e5f-8a9b-0123456789ab"
	peer := newTestPeerIdentity(t, id)
	fingerprint := peer.Fingerprint()
	pin := TrustedPeer{Fingerprint: hex.EncodeToString(fingerprint[:])}
	otherKey := newTestPeerIdentity(t, id).Fingerprint()
	changedPin := TrustedPeer{Fingerprint: hex.EncodeToString(otherKey[:])}
	for _, tc := range []struct {
		name    string
		peers   map[metadata.PeerId]TrustedPeer
		corrupt bool
		wantErr string
	}{
		{name: "unknown with no document"},
		{name: "unknown with unrelated pin", peers: map[metadata.PeerId]TrustedPeer{"another-peer": changedPin}},
		{name: "matching pin", peers: map[metadata.PeerId]TrustedPeer{id: pin}},
		{name: "changed fingerprint", peers: map[metadata.PeerId]TrustedPeer{id: changedPin}, wantErr: "fingerprint changed"},
		{name: "legacy UUID spelling", peers: map[metadata.PeerId]TrustedPeer{strings.ToUpper(id): pin}},
		{name: "changed key with legacy UUID spelling", peers: map[metadata.PeerId]TrustedPeer{strings.ToUpper(id): changedPin}, wantErr: "fingerprint changed"},
		{name: "corrupt document", corrupt: true, wantErr: "read trusted peers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			docs, err := openDocumentsIn(dir, "file")
			require.NoError(t, err)
			path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
			if tc.corrupt {
				require.NoError(t, os.WriteFile(path, []byte("invalid JSON"), 0600))
			} else if tc.peers != nil {
				require.NoError(t, docs.trustedPeers.Write(&TrustedPeersDocument{Peers: tc.peers}))
			}

			var before []byte
			if tc.corrupt || tc.peers != nil {
				before, err = os.ReadFile(path)
				require.NoError(t, err)
			}

			err = docs.checkPeerTrust(peer)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
			if before != nil {
				after, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, before, after)
			}
		})
	}
}

func TestOpenDocumentsRejectsUnknownKeyStore(t *testing.T) {
	docs, err := openDocuments("unknown")
	require.ErrorContains(t, err, "AIRLINK_KEY_STORE")
	require.Nil(t, docs)
}

func TestOpenDocumentsWithoutConfigDir(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("AppData", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("home", "")

	docs, err := openDocuments("file")
	require.Error(t, err)
	require.Nil(t, docs)
}
