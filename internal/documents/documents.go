package documents

import (
	"fmt"
	"os"
	"path/filepath"

	"airlink/internal/metadata"
	"airlink/internal/storage"
)

// Store holds shared document handles and the identity's private key store.
type Store struct {
	Profile      *storage.Document[ProfileDocument]
	TrustedPeers *storage.Document[TrustedPeersDocument]
	Settings     *storage.Document[SettingsDocument]
	privateKey   PrivateKeyStore
}

func OpenDocuments(keyStore string) (*Store, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}
	return OpenDocumentsIn(filepath.Join(configDir, metadata.StorageDirectoryName), keyStore)
}

func OpenDocumentsIn(dir, keyStore string) (*Store, error) {
	profile, err := openProfileDocument(dir)
	if err != nil {
		return nil, err
	}

	trustedPeers, err := openTrustedPeersDocument(dir)
	if err != nil {
		return nil, err
	}

	settings, err := openSettingsDocument(dir)
	if err != nil {
		return nil, err
	}

	keys, err := OpenPrivateKeyStore(dir, keyStore)
	if err != nil {
		return nil, fmt.Errorf("configure %s: %w", metadata.KeyStoreEnvVar, err)
	}

	return &Store{
		Profile:      profile,
		TrustedPeers: trustedPeers,
		Settings:     settings,
		privateKey:   keys,
	}, nil
}
