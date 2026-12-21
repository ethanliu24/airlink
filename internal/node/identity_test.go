package node

import (
	"airlink/internal/documents"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

type failingKeySave struct {
	documents.PrivateKeyStore
	save func(*security.Identity) error
}

func (s failingKeySave) Save(identity *security.Identity) error {
	return s.save(identity)
}

// stubKeyStore exercises identity coordination independently of the
// keyring and PEM implementations.
type stubKeyStore struct {
	load func() (*security.Identity, error)
	save func(*security.Identity) error
}

func (s stubKeyStore) Load() (*security.Identity, error)      { return s.load() }
func (s stubKeyStore) Save(identity *security.Identity) error { return s.save(identity) }
func (s stubKeyStore) Backend() documents.KeyStore            { return documents.KeyStoreKeyring }

func TestIdentityRollbackAndRetry(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	denied := errors.New("key write denied")
	docs.privateKey = failingKeySave{docs.privateKey, func(*security.Identity) error {
		_, err := docs.Profile.Read()
		require.NoError(t, err)
		return denied
	}}

	_, _, err := docs.LoadOrCreateIdentity()
	require.ErrorIs(t, err, denied)
	_, err = docs.Profile.Read()
	require.ErrorIs(t, err, os.ErrNotExist)

	_, _, err = testDocumentsIn(t, dir).LoadOrCreateIdentity()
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
	_, _, err := docs.LoadOrCreateIdentity()
	require.ErrorIs(t, err, lateErr)
	_, id, err := testDocumentsIn(t, dir).LoadOrCreateIdentity()
	require.NoError(t, err)
	require.Equal(t, fingerprint, id.Fingerprint())
}

func TestIdentityRollbackPreservesChangedProfile(t *testing.T) {
	docs := testDocuments(t)
	other, err := documents.NewProfileDocument()
	require.NoError(t, err)
	saveErr := errors.New("save failed")
	docs.privateKey = failingKeySave{docs.privateKey, func(*security.Identity) error {
		require.NoError(t, docs.Profile.Write(other))
		return saveErr
	}}
	_, _, err = docs.LoadOrCreateIdentity()
	require.ErrorIs(t, err, saveErr)
	require.NotErrorAs(t, err, new(*IncompleteIdentityError))
	require.ErrorContains(t, err, "roll back node profile")
	got, err := docs.Profile.Read()
	require.NoError(t, err)
	require.Equal(t, other, got)
}

func TestIdentityRollbackWhenKeyringBecomesUnavailable(t *testing.T) {
	docs := testDocuments(t)
	saveErr := errors.New("keyring write interrupted")
	readErr := errors.New("keyring unavailable")
	var lookupErr error = documents.ErrPrivateKeyNotFound
	docs.privateKey = stubKeyStore{
		load: func() (*security.Identity, error) { return nil, lookupErr },
		save: func(*security.Identity) error {
			lookupErr = readErr
			return saveErr
		},
	}
	_, _, err := docs.LoadOrCreateIdentity()
	require.ErrorIs(t, err, saveErr)
	require.ErrorIs(t, err, readErr)
	require.NotErrorAs(t, err, new(*IncompleteIdentityError))
	_, err = docs.Profile.Read()
	require.NoError(t, err)
}

func TestIncompleteIdentityIsPreserved(t *testing.T) {
	t.Run("profile only", func(t *testing.T) {
		docs := testDocuments(t)
		profile, err := documents.NewProfileDocument()
		require.NoError(t, err)
		require.NoError(t, docs.Profile.Create(profile))
		_, _, err = docs.LoadOrCreateIdentity()
		require.ErrorIs(t, err, documents.ErrPrivateKeyNotFound)

		var incomplete *IncompleteIdentityError
		require.ErrorAs(t, err, &incomplete)
		require.Equal(t, IdentityPrivateKey, incomplete.Missing)
		require.Equal(t, documents.KeyStoreFile, incomplete.Backend)

		got, err := docs.Profile.Read()
		require.NoError(t, err)
		require.Equal(t, profile, got)
		_, err = docs.privateKey.Load()
		require.ErrorIs(t, err, documents.ErrPrivateKeyNotFound)
	})
	t.Run("key only", func(t *testing.T) {
		docs := testDocuments(t)
		id, err := security.GenerateIdentity()
		require.NoError(t, err)
		require.NoError(t, docs.privateKey.Save(id))
		_, _, err = docs.LoadOrCreateIdentity()
		require.ErrorIs(t, err, os.ErrNotExist)

		var incomplete *IncompleteIdentityError
		require.ErrorAs(t, err, &incomplete)
		require.Equal(t, IdentityProfile, incomplete.Missing)
		require.Equal(t, documents.KeyStoreFile, incomplete.Backend)

		got, err := docs.privateKey.Load()
		require.NoError(t, err)
		require.Equal(t, id.Fingerprint(), got.Fingerprint())
		_, err = docs.Profile.Read()
		require.ErrorIs(t, err, os.ErrNotExist)
	})
}

func TestIdentityBackendSwitchPreservesOriginal(t *testing.T) {
	if documents.DefaultKeyStore() != documents.KeyStoreKeyring {
		t.Skip("keyring backend unavailable on this platform")
	}

	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)

	dir := t.TempDir()
	profile, identity, err := LoadOrCreateIdentityIn(dir, documents.KeyStoreFile)
	require.NoError(t, err)

	_, _, err = LoadOrCreateIdentityIn(dir, "")
	require.ErrorIs(t, err, documents.ErrPrivateKeyNotFound)

	var incomplete *IncompleteIdentityError
	require.ErrorAs(t, err, &incomplete)
	require.Equal(t, IdentityPrivateKey, incomplete.Missing)
	require.Equal(t, documents.KeyStoreKeyring, incomplete.Backend)

	keys, err := documents.OpenPrivateKeyStore(dir, documents.KeyStoreKeyring)
	require.NoError(t, err)
	_, err = keys.Load()
	require.ErrorIs(t, err, documents.ErrPrivateKeyNotFound)

	reopened, restored, err := LoadOrCreateIdentityIn(dir, documents.KeyStoreFile)
	require.NoError(t, err)
	require.Equal(t, profile, reopened)
	require.Equal(t, identity.Fingerprint(), restored.Fingerprint())
}

func TestIdentityRestartPreservesProfileAndFiles(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	profile, id, err := docs.LoadOrCreateIdentity()
	require.NoError(t, err)
	profile.DisplayName = "Custom device name"
	require.NoError(t, docs.Profile.Write(profile))

	// Whitespace makes a redundant profile rewrite observable.
	path := filepath.Join(dir, metadata.IdentityDocumentName)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	data = append(data, '\n')
	require.NoError(t, os.WriteFile(path, data, 0600))
	keyPath := filepath.Join(dir, metadata.PrivateKeyDocumentName)
	key, err := os.ReadFile(keyPath)
	require.NoError(t, err)

	got, restored, err := testDocumentsIn(t, dir).LoadOrCreateIdentity()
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
	a, first, err := testDocuments(t).LoadOrCreateIdentity()
	require.NoError(t, err)
	b, second, err := testDocuments(t).LoadOrCreateIdentity()
	require.NoError(t, err)
	require.NotEqual(t, a.NodeId, b.NodeId)
	require.NotEqual(t, first.Fingerprint(), second.Fingerprint())
}

func TestIdentityProfileCreationFailureSkipsKeySave(t *testing.T) {
	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	// Fail encoding after opening the staging file.
	bad, err := storage.OpenDocumentIn(dir, metadata.IdentityDocumentName, &storage.JSONCodec[documents.ProfileDocument]{}, nil)
	require.NoError(t, err)
	docs.Profile = bad
	docs.privateKey = failingKeySave{docs.privateKey, func(*security.Identity) error {
		t.Fatal("saved a key before creating the profile")
		return nil
	}}
	_, _, err = docs.LoadOrCreateIdentity()
	require.ErrorContains(t, err, "create node profile")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
	_, _, err = testDocumentsIn(t, dir).LoadOrCreateIdentity()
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
	_, _, err = docs.LoadOrCreateIdentity()
	require.ErrorIs(t, err, os.ErrExist)
	_, err = other.Profile.Read()
	require.ErrorIs(t, err, os.ErrNotExist)
	saved, err := other.privateKey.Load()
	require.NoError(t, err)
	require.Equal(t, winner.Fingerprint(), saved.Fingerprint())
}

func TestIdentityKeyringFailureAndRestart(t *testing.T) {
	dir := t.TempDir()
	var value *security.Identity
	var writes int
	locked := errors.New("locked")
	readErr, writeErr := locked, os.ErrPermission
	open := func() *store {
		docs := testDocumentsIn(t, dir)
		docs.privateKey = stubKeyStore{
			load: func() (*security.Identity, error) {
				if readErr != nil {
					return nil, readErr
				}
				if value == nil {
					return nil, documents.ErrPrivateKeyNotFound
				}
				return value, nil
			},
			save: func(v *security.Identity) error {
				writes++
				if writeErr == nil {
					value = v
				}
				return writeErr
			},
		}
		return docs
	}
	_, _, err := open().LoadOrCreateIdentity()
	require.ErrorIs(t, err, locked)
	require.Zero(t, writes)
	require.False(t, open().Profile.Exists())

	readErr = nil
	_, _, err = open().LoadOrCreateIdentity()
	require.ErrorIs(t, err, os.ErrPermission)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)

	writeErr = nil
	profile, id, err := open().LoadOrCreateIdentity()
	require.NoError(t, err)
	got, restored, err := open().LoadOrCreateIdentity()
	require.NoError(t, err)
	require.Equal(t, profile, got)
	require.Equal(t, id.Fingerprint(), restored.Fingerprint())
	require.Equal(t, 2, writes)
	require.NoFileExists(t, filepath.Join(dir, metadata.PrivateKeyDocumentName))

	for _, cause := range []error{locked, os.ErrPermission, os.ErrNotExist} {
		readErr = cause
		_, _, err := open().LoadOrCreateIdentity()
		require.ErrorIs(t, err, cause)
		require.NotErrorAs(t, err, new(*IncompleteIdentityError))
	}

	require.Equal(t, 2, writes)
	saved, err := open().Profile.Read()
	require.NoError(t, err)
	require.Equal(t, profile, saved)
}

// Both starters must observe empty storage before either can create the profile.
type concurrentKeyLoad struct {
	documents.PrivateKeyStore
	ready *sync.WaitGroup
}

func (s concurrentKeyLoad) Load() (*security.Identity, error) {
	id, err := s.PrivateKeyStore.Load()
	s.ready.Done()
	s.ready.Wait()
	return id, err
}

func TestIdentityConcurrentFirstStart(t *testing.T) {
	dir := t.TempDir()
	var ready sync.WaitGroup
	ready.Add(2)
	type result struct {
		profile *documents.ProfileDocument
		id      *security.Identity
		err     error
	}
	results := make(chan result, 2)
	for range 2 {
		docs := testDocumentsIn(t, dir)
		docs.privateKey = concurrentKeyLoad{docs.privateKey, &ready}
		go func() {
			profile, id, err := docs.LoadOrCreateIdentity()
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
	profile, id, err := testDocumentsIn(t, dir).LoadOrCreateIdentity()
	require.NoError(t, err)
	require.Equal(t, winner.profile, profile)
	require.Equal(t, winner.id.Fingerprint(), id.Fingerprint())
}
