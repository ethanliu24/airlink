package documents

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"

	"github.com/zalando/go-keyring"
)

// ErrPrivateKeyNotFound indicates a missing key. The profile may still exist.
var ErrPrivateKeyNotFound = errors.New("Airlink private key not found")

type KeyStore string

const (
	KeyStoreFile    KeyStore = "file"
	KeyStoreKeyring KeyStore = "keyring"
)

// PrivateKeyStore saves a new identity's key without replacing existing entries.
// Load reconstructs the identity with a fresh certificate.
type PrivateKeyStore interface {
	Load() (*security.Identity, error)
	Save(*security.Identity) error
	Backend() KeyStore
}

// DefaultKeyStore returns the platform's default private key backend.
func DefaultKeyStore() KeyStore {
	switch runtime.GOOS {
	case "darwin", "windows", "linux":
		return KeyStoreKeyring
	default:
		return KeyStoreFile
	}
}

// OpenPrivateKeyStore selects "keyring", "file", or the platform default ("")
// for an absolute profile directory without accessing any stored key.
// Linux needs a session bus and Secret Service. For headless use, set
// AIRLINK_KEY_STORE=file on every launch. Keyring errors never select PEM.
func OpenPrivateKeyStore(dir string, backend KeyStore) (PrivateKeyStore, error) {
	if !filepath.IsAbs(dir) {
		return nil, errors.New("private key directory must be absolute")
	}
	dir = filepath.Clean(dir)
	if backend == "" {
		backend = DefaultKeyStore()
	}

	switch backend {
	case KeyStoreKeyring:
		if DefaultKeyStore() != KeyStoreKeyring {
			return nil, fmt.Errorf("unsupported keyring platform %s", runtime.GOOS)
		}
		// The lookup must work before a node UUID exists.
		return &keyringStore{
			dir:     dir,
			account: fmt.Sprintf("%s%x", metadata.KeyringAccountPrefix, sha256.Sum256([]byte(dir))),
			get:     keyring.Get,
			set:     keyring.Set,
		}, nil
	case KeyStoreFile:
		doc, err := storage.OpenDocumentIn(dir, metadata.PrivateKeyDocumentName, storage.PEMCodec{}, nil)
		if err != nil {
			return nil, err
		}
		return &pemStore{doc}, nil
	default:
		return nil, errors.New("private key backend must be keyring or file")
	}
}

// pemStore writes an unencrypted key. Windows access depends on inherited ACLs.
type pemStore struct {
	doc *storage.Document[pem.Block]
}

const privateKeyBlock = "PRIVATE KEY"

func (s *pemStore) Backend() KeyStore {
	return KeyStoreFile
}

func (s *pemStore) Load() (*security.Identity, error) {
	block, err := s.doc.Read()
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrPrivateKeyNotFound
	}
	if err != nil {
		return nil, err
	}
	if block.Type != privateKeyBlock || len(block.Headers) != 0 {
		return nil, errors.New("expected a PRIVATE KEY block without headers")
	}
	return security.IdentityFromPKCS8(block.Bytes)
}

func (s *pemStore) Save(identity *security.Identity) error {
	der, err := identity.MarshalPrivateKey()
	if err != nil {
		return err
	}
	return s.doc.Create(&pem.Block{Type: privateKeyBlock, Bytes: der})
}

type keyringStore struct {
	dir, account string
	get          func(service, account string) (string, error)
	set          func(service, account, value string) error
}

func (s *keyringStore) Backend() KeyStore {
	return KeyStoreKeyring
}

func (s *keyringStore) Load() (*security.Identity, error) {
	value, err := s.get(metadata.KeyringService, s.account)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil, ErrPrivateKeyNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read identity key from keyring: %w", err)
	}

	der, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil {
		return nil, fmt.Errorf("decode keyring identity: %w", err)
	}
	return security.IdentityFromPKCS8(der)
}

func (s *keyringStore) Save(identity *security.Identity) (err error) {
	der, err := identity.MarshalPrivateKey()
	if err != nil {
		return err
	}

	// Set is an upsert. Serialize the check and write across Airlink processes
	// sharing this profile. The lock directory never contains key material.
	// Only remove a stale lock after stopping all writers.
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	lock := filepath.Join(s.dir, metadata.PrivateKeyLockName)
	if err := os.Mkdir(lock, 0700); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("identity key creation locked at %q", lock)
		}
		return fmt.Errorf("lock identity key for creation: %w", err)
	}
	defer func() {
		err = errors.Join(err, os.Remove(lock))
	}()

	_, err = s.get(metadata.KeyringService, s.account)
	if err == nil {
		return os.ErrExist
	}
	if !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("check keyring before saving identity: %w", err)
	}

	value := base64.StdEncoding.EncodeToString(der)
	if err := s.set(metadata.KeyringService, s.account, value); err != nil {
		return fmt.Errorf("save identity key to keyring: %w", err)
	}
	// A dismissed native prompt may leave the entry unwritten.
	saved, err := s.get(metadata.KeyringService, s.account)
	if err != nil {
		return fmt.Errorf("verify saved keyring identity: %w", err)
	}
	if saved != value {
		return errors.New("keyring did not save the expected identity")
	}
	return nil
}
