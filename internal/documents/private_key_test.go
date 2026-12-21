package documents

import (
	"bytes"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"airlink/internal/metadata"
	"airlink/internal/security"

	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestPrivateKeySelection(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenPrivateKeyStore(dir, "")
	require.NoError(t, err)
	switch runtime.GOOS {
	case "darwin", "windows", "linux":
		require.IsType(t, &keyringStore{}, store)
	default:
		require.IsType(t, &pemStore{}, store)
		_, err = OpenPrivateKeyStore(dir, KeyStoreKeyring)
		require.Error(t, err)
	}

	store, err = OpenPrivateKeyStore(dir, KeyStoreFile)
	require.NoError(t, err)
	require.IsType(t, &pemStore{}, store)
	_, err = OpenPrivateKeyStore(dir, "unknown")
	require.Error(t, err)
	_, err = OpenPrivateKeyStore("relative", "")
	require.Error(t, err)
}

func TestPrivateKeyRoundTrip(t *testing.T) {
	for _, backend := range []KeyStore{KeyStoreFile, KeyStoreKeyring} {
		t.Run(string(backend), func(t *testing.T) {
			if backend == KeyStoreKeyring && runtime.GOOS != "darwin" && runtime.GOOS != "windows" && runtime.GOOS != "linux" {
				t.Skip("no native keyring on this platform")
			}
			dir := t.TempDir()
			path := filepath.Join(dir, metadata.PrivateKeyDocumentName)
			keyring.MockInit()
			t.Cleanup(keyring.MockRestore)
			open := func() PrivateKeyStore {
				t.Helper()
				store, err := OpenPrivateKeyStore(dir, backend)
				require.NoError(t, err)
				return store
			}

			store := open()
			_, err := store.Load()
			require.ErrorIs(t, err, ErrPrivateKeyNotFound)
			require.NoFileExists(t, path)
			first, err := security.GenerateIdentity()
			require.NoError(t, err)
			require.NoError(t, store.Save(first))

			other, err := security.GenerateIdentity()
			require.NoError(t, err)
			require.ErrorIs(t, open().Save(other), os.ErrExist)
			loaded, err := open().Load()
			require.NoError(t, err)
			require.Equal(t, first.Fingerprint(), loaded.Fingerprint())
			require.NoError(t, security.ValidateCertificate(loaded.TLSCertificate().Leaf))

			der, err := first.MarshalPrivateKey()
			require.NoError(t, err)
			if backend == KeyStoreFile {
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				block, rest := pem.Decode(data)
				require.NotNil(t, block)
				require.Empty(t, rest)
				require.Equal(t, "PRIVATE KEY", block.Type)
				require.True(t, bytes.Equal(block.Bytes, der))
				if runtime.GOOS != "windows" {
					info, err := os.Stat(path)
					require.NoError(t, err)
					require.Zero(t, info.Mode().Perm()&0077)
				}
			} else {
				value, err := keyring.Get(metadata.KeyringService, store.(*keyringStore).account)
				require.NoError(t, err)
				require.True(t, value == base64.StdEncoding.EncodeToString(der))
				separate, err := OpenPrivateKeyStore(t.TempDir(), KeyStoreKeyring)
				require.NoError(t, err)
				_, err = separate.Load()
				require.ErrorIs(t, err, ErrPrivateKeyNotFound)
				entries, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Empty(t, entries)
			}
		})
	}
}

func TestPEMStorePreservesInvalidKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, metadata.PrivateKeyDocumentName)
	store, err := OpenPrivateKeyStore(dir, KeyStoreFile)
	require.NoError(t, err)
	identity, err := security.GenerateIdentity()
	require.NoError(t, err)
	der, err := identity.MarshalPrivateKey()
	require.NoError(t, err)

	for _, data := range [][]byte{
		[]byte("broken"),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("bad DER")}),
	} {
		require.NoError(t, os.WriteFile(path, data, 0600))
		_, err := store.Load()
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrPrivateKeyNotFound)
		require.ErrorIs(t, store.Save(identity), os.ErrExist)
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.True(t, bytes.Equal(got, data))
	}
}

func TestKeyringFailures(t *testing.T) {
	dir := t.TempDir()
	identity, err := security.GenerateIdentity()
	require.NoError(t, err)
	denied := errors.New("denied")
	locked := errors.New("locked")
	for _, test := range []struct {
		name                    string
		value                   string
		getErr, setErr, saveErr error
	}{
		{"locked", "", locked, nil, locked},
		{"unavailable", "", os.ErrNotExist, nil, os.ErrNotExist},
		{"denied", "", keyring.ErrNotFound, denied, denied},
		{"invalid base64", "not base64!", nil, nil, os.ErrExist},
		{"invalid DER", "YWJj", nil, nil, os.ErrExist},
		{"empty", "", nil, nil, os.ErrExist},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &keyringStore{
				dir: dir,
				get: func(_, _ string) (string, error) { return test.value, test.getErr },
				set: func(_, _, _ string) error {
					require.ErrorIs(t, test.getErr, keyring.ErrNotFound)
					return test.setErr
				},
			}
			_, err := store.Load()
			require.Error(t, err)
			if test.getErr == keyring.ErrNotFound {
				require.ErrorIs(t, err, ErrPrivateKeyNotFound)
			} else {
				require.NotErrorIs(t, err, ErrPrivateKeyNotFound)
				if test.getErr != nil {
					require.ErrorIs(t, err, test.getErr)
				}
			}
			require.ErrorIs(t, store.Save(identity), test.saveErr)
			require.NoFileExists(t, filepath.Join(dir, metadata.PrivateKeyDocumentName))
			require.NoDirExists(t, filepath.Join(dir, metadata.PrivateKeyLockName))
		})
	}
}

func TestKeyringSaveExcludesOtherWritersAndChecksResult(t *testing.T) {
	identity, err := security.GenerateIdentity()
	require.NoError(t, err)
	dir := t.TempDir()
	store := &keyringStore{
		dir: dir,
		get: func(_, _ string) (string, error) { return "", keyring.ErrNotFound },
		set: func(_, _, _ string) error {
			other := &keyringStore{dir: dir}
			require.ErrorContains(t, other.Save(identity), "locked")
			return nil // simulate a dismissed prompt
		},
	}
	require.ErrorIs(t, store.Save(identity), keyring.ErrNotFound)
	require.NoDirExists(t, filepath.Join(dir, metadata.PrivateKeyLockName))
}
