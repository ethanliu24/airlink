package node

import (
	"airlink/internal/discovery"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func testDocuments(t *testing.T) *documents {
	t.Helper()
	return testDocumentsIn(t, t.TempDir())
}

func testDocumentsIn(t *testing.T, dir string) *documents {
	t.Helper()
	profile, err := storage.OpenDocumentIn(dir, metadata.IdentityDocumentName,
		&storage.JSONCodec[ProfileDocument]{Version: metadata.IdentityDocumentVersion}, nil)
	require.NoError(t, err)
	keys, err := openPrivateKeyStore(dir, "file")
	require.NoError(t, err)
	return &documents{profile: profile, privateKey: keys}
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

func TestNewP2PNodeStoresAndAdvertisesIdentity(t *testing.T) {
	addr, err := CreateUDPAddress(nodeTestIP, 1234)
	require.NoError(t, err)

	var receivedID metadata.PeerId
	var receivedName string

	p2pNode, err := newP2PNode(
		addr,
		testDocuments(t),
		mockListen,
		mockOpenReader,
		func(_ *net.UDPAddr, nodeID metadata.PeerId, name string) (discovery.Discovery, error) {
			receivedID = nodeID
			receivedName = name

			return &mockMDNSDiscovery{
				start: func() error { return nil },
				stop:  func() error { return nil },
			}, nil
		},
	)

	require.NoError(t, err)
	t.Cleanup(p2pNode.Cleanup)

	assert.NotEmpty(t, p2pNode.NodeID())
	assert.Equal(t, p2pNode.NodeID(), receivedID)
	profile, err := p2pNode.profileDocument.Read()
	require.NoError(t, err)
	require.Equal(t, receivedID, profile.NodeId)
	id, err := uuid.Parse(profile.NodeId)
	require.NoError(t, err)
	require.Equal(t, uuid.Version(7), id.Version())
	require.False(t, profile.CreatedAt.IsZero())
	wantName, err := defaultDisplayName()
	require.NoError(t, err)
	require.NotEmpty(t, wantName)
	require.Equal(t, wantName, profile.DisplayName)
	require.Equal(t, profile.DisplayName, receivedName)
}

func TestNewP2PNodeRestoresIdentity(t *testing.T) {
	addr1, err := CreateUDPAddress(nodeTestIP, 1111)
	require.NoError(t, err)

	addr2, err := CreateUDPAddress(nodeTestIP, 2222)
	require.NoError(t, err)

	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	node1, err := newP2PNode(addr1, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery)
	require.NoError(t, err)
	node1.Cleanup()
	docs = testDocumentsIn(t, dir)

	node2, err := newP2PNode(addr2, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery)
	require.NoError(t, err)
	t.Cleanup(node2.Cleanup)

	assert.Equal(t, node1.NodeID(), node2.NodeID())
	assert.Equal(t, node1.identity.Fingerprint(), node2.identity.Fingerprint())
	saved, err := docs.profile.Read()
	require.NoError(t, err)
	require.Equal(t, node2.NodeID(), saved.NodeId)
}

type failingKeySave struct {
	privateKeyStore
	save func(*security.Identity) error
}

func (s failingKeySave) Save(identity *security.Identity) error {
	return s.save(identity)
}

func TestIdentityRollbackAndRetry(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	denied := errors.New("key write denied")
	docs.privateKey = failingKeySave{docs.privateKey, func(*security.Identity) error {
		_, err := docs.profile.Read()
		require.NoError(t, err)
		return denied
	}}

	_, _, err := docs.loadOrCreateIdentity()
	require.ErrorIs(t, err, denied)
	_, err = docs.profile.Read()
	require.ErrorIs(t, err, os.ErrNotExist)

	_, _, err = testDocumentsIn(t, dir).loadOrCreateIdentity()
	require.NoError(t, err)
}

func TestIdentityKeepsCommittedPairOnLateSaveError(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	keys := docs.privateKey
	lateErr := errors.New("cleanup failed")
	var fingerprint [32]byte
	docs.privateKey = failingKeySave{keys, func(id *security.Identity) error {
		require.NoError(t, keys.Save(id))
		fingerprint = id.Fingerprint()
		return lateErr
	}}
	_, _, err := docs.loadOrCreateIdentity()
	require.ErrorIs(t, err, lateErr)
	_, id, err := testDocumentsIn(t, dir).loadOrCreateIdentity()
	require.NoError(t, err)
	require.Equal(t, fingerprint, id.Fingerprint())
}

func TestIdentityRollbackPreservesChangedProfile(t *testing.T) {
	docs := testDocuments(t)
	other, err := newProfileDocument()
	require.NoError(t, err)
	saveErr := errors.New("save failed")
	docs.privateKey = failingKeySave{docs.privateKey, func(*security.Identity) error {
		require.NoError(t, docs.profile.Write(other))
		return saveErr
	}}
	_, _, err = docs.loadOrCreateIdentity()
	require.ErrorIs(t, err, saveErr)
	require.ErrorContains(t, err, "roll back node profile")
	got, err := docs.profile.Read()
	require.NoError(t, err)
	require.Equal(t, other, got)
}

func TestIdentityRollbackWhenKeyringBecomesUnavailable(t *testing.T) {
	docs := testDocuments(t)
	saveErr := errors.New("keyring write interrupted")
	readErr := errors.New("keyring unavailable")
	var lookupErr error = keyring.ErrNotFound
	docs.privateKey = &keyringStore{
		dir: t.TempDir(),
		get: func(_, _ string) (string, error) { return "", lookupErr },
		set: func(_, _, _ string) error {
			lookupErr = readErr
			return saveErr
		},
	}
	_, _, err := docs.loadOrCreateIdentity()
	require.ErrorIs(t, err, saveErr)
	require.ErrorIs(t, err, readErr)
	_, err = docs.profile.Read()
	require.NoError(t, err)
}

func TestIncompleteIdentityIsPreserved(t *testing.T) {
	t.Run("profile only", func(t *testing.T) {
		docs := testDocuments(t)
		profile, err := newProfileDocument()
		require.NoError(t, err)
		require.NoError(t, docs.profile.Create(profile))
		_, _, err = docs.loadOrCreateIdentity()
		require.ErrorIs(t, err, ErrPrivateKeyNotFound)
		got, err := docs.profile.Read()
		require.NoError(t, err)
		require.Equal(t, profile, got)
		_, err = docs.privateKey.Load()
		require.ErrorIs(t, err, ErrPrivateKeyNotFound)
	})
	t.Run("key only", func(t *testing.T) {
		docs := testDocuments(t)
		id, err := security.GenerateIdentity()
		require.NoError(t, err)
		require.NoError(t, docs.privateKey.Save(id))
		_, _, err = docs.loadOrCreateIdentity()
		require.ErrorIs(t, err, os.ErrNotExist)
		got, err := docs.privateKey.Load()
		require.NoError(t, err)
		require.Equal(t, id.Fingerprint(), got.Fingerprint())
		_, err = docs.profile.Read()
		require.ErrorIs(t, err, os.ErrNotExist)
	})
}

func TestIdentityRestartPreservesProfileAndFiles(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	profile, id, err := docs.loadOrCreateIdentity()
	require.NoError(t, err)
	profile.DisplayName = "Custom device name"
	require.NoError(t, docs.profile.Write(profile))

	// Whitespace makes a redundant profile rewrite observable.
	path := filepath.Join(dir, metadata.IdentityDocumentName)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	data = append(data, '\n')
	require.NoError(t, os.WriteFile(path, data, 0600))
	keyPath := filepath.Join(dir, metadata.PrivateKeyDocumentName)
	key, err := os.ReadFile(keyPath)
	require.NoError(t, err)

	got, restored, err := testDocumentsIn(t, dir).loadOrCreateIdentity()
	require.NoError(t, err)
	require.Equal(t, profile, got)
	require.Equal(t, id.Fingerprint(), restored.Fingerprint())
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, data, after)
	afterKey, err := os.ReadFile(keyPath)
	require.NoError(t, err)
	require.True(t, bytes.Equal(key, afterKey), "private key changed during restart")
}

func TestIdentitySeparateProfiles(t *testing.T) {
	a, first, err := testDocuments(t).loadOrCreateIdentity()
	require.NoError(t, err)
	b, second, err := testDocuments(t).loadOrCreateIdentity()
	require.NoError(t, err)
	require.NotEqual(t, a.NodeId, b.NodeId)
	require.NotEqual(t, first.Fingerprint(), second.Fingerprint())
}

func TestIdentityRejectsCorruptStorageBeforeListening(t *testing.T) {
	for _, tc := range []struct {
		name, file, contents, want string
	}{
		{"broken JSON", metadata.IdentityDocumentName, "{", "read node profile"},
		{"unknown version", metadata.IdentityDocumentName, `{"version":99,"data":{}}`, "read node profile"},
		{"broken PEM", metadata.PrivateKeyDocumentName, "broken", "load private key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.file)
			require.NoError(t, os.WriteFile(path, []byte(tc.contents), 0600))
			listen := func(string, *net.UDPAddr) (*net.UDPConn, error) {
				t.Fatal("started listening with invalid storage")
				return nil, nil
			}
			n, err := newP2PNode(&net.UDPAddr{}, testDocumentsIn(t, dir), listen, mockOpenReader, newNoopMDNSDiscovery)
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, n)
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.True(t, string(got) == tc.contents)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
		})
	}
}

func TestIdentityProfileCreationFailureSkipsKeySave(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	// Fail encoding after opening the staging file.
	bad, err := storage.OpenDocumentIn(dir, metadata.IdentityDocumentName, &storage.JSONCodec[ProfileDocument]{}, nil)
	require.NoError(t, err)
	docs.profile = bad
	docs.privateKey = failingKeySave{docs.privateKey, func(*security.Identity) error {
		t.Fatal("saved a key before creating the profile")
		return nil
	}}
	_, _, err = docs.loadOrCreateIdentity()
	require.ErrorContains(t, err, "create node profile")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
	_, _, err = testDocumentsIn(t, dir).loadOrCreateIdentity()
	require.NoError(t, err)
}

func TestIdentityRollbackKeepsCompetingKey(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	other := testDocumentsIn(t, dir)
	winner, err := security.GenerateIdentity()
	require.NoError(t, err)
	keys := docs.privateKey
	docs.privateKey = failingKeySave{keys, func(id *security.Identity) error {
		require.NoError(t, other.privateKey.Save(winner))
		return keys.Save(id)
	}}
	_, _, err = docs.loadOrCreateIdentity()
	require.ErrorIs(t, err, os.ErrExist)
	_, err = other.profile.Read()
	require.ErrorIs(t, err, os.ErrNotExist)
	saved, err := other.privateKey.Load()
	require.NoError(t, err)
	require.Equal(t, winner.Fingerprint(), saved.Fingerprint())
}

func TestIdentityKeyringFailureAndRestart(t *testing.T) {
	dir := t.TempDir()
	var value string
	var writes int
	locked := errors.New("locked")
	readErr, writeErr := locked, os.ErrPermission
	open := func() *documents {
		docs := testDocumentsIn(t, dir)
		docs.privateKey = &keyringStore{
			dir: dir,
			get: func(_, _ string) (string, error) {
				if readErr != nil {
					return "", readErr
				}
				if value == "" {
					return "", keyring.ErrNotFound
				}
				return value, nil
			},
			set: func(_, _, v string) error {
				writes++
				if writeErr == nil {
					value = v
				}
				return writeErr
			},
		}
		return docs
	}
	_, _, err := open().loadOrCreateIdentity()
	require.ErrorIs(t, err, locked)
	require.Zero(t, writes)
	require.False(t, open().profile.Exists())

	readErr = nil
	_, _, err = open().loadOrCreateIdentity()
	require.ErrorIs(t, err, os.ErrPermission)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)

	writeErr = nil
	profile, id, err := open().loadOrCreateIdentity()
	require.NoError(t, err)
	got, restored, err := open().loadOrCreateIdentity()
	require.NoError(t, err)
	require.Equal(t, profile, got)
	require.Equal(t, id.Fingerprint(), restored.Fingerprint())
	require.Equal(t, 2, writes)
	require.NoFileExists(t, filepath.Join(dir, metadata.PrivateKeyDocumentName))
}

// Both starters must observe empty storage before either can create the profile.
type concurrentKeyLoad struct {
	privateKeyStore
	ready *sync.WaitGroup
}

func (s concurrentKeyLoad) Load() (*security.Identity, error) {
	id, err := s.privateKeyStore.Load()
	s.ready.Done()
	s.ready.Wait()
	return id, err
}

func TestIdentityConcurrentFirstStart(t *testing.T) {
	dir := t.TempDir()
	var ready sync.WaitGroup
	ready.Add(2)
	type result struct {
		profile *ProfileDocument
		id      *security.Identity
		err     error
	}
	results := make(chan result, 2)
	for range 2 {
		docs := testDocumentsIn(t, dir)
		docs.privateKey = concurrentKeyLoad{docs.privateKey, &ready}
		go func() {
			profile, id, err := docs.loadOrCreateIdentity()
			results <- result{profile, id, err}
		}()
	}
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	require.NoError(t, winner.err)
	require.ErrorIs(t, loser.err, os.ErrExist)
	require.Nil(t, loser.profile)
	require.Nil(t, loser.id)
	profile, id, err := testDocumentsIn(t, dir).loadOrCreateIdentity()
	require.NoError(t, err)
	require.Equal(t, winner.profile, profile)
	require.Equal(t, winner.id.Fingerprint(), id.Fingerprint())
}
