package node

import (
	"airlink/internal/documents"
	"airlink/internal/metadata"
	"airlink/internal/storage"
	"fmt"
	"os"
	"path/filepath"
)

type store struct {
	Profile         *storage.Document[documents.ProfileDocument]
	TrustedPeers    *storage.Document[documents.TrustedPeersDocument]
	Settings        *storage.Document[documents.SettingsDocument]
	TransferHistory *storage.Document[documents.TransferHistoryDocument]
	privateKey      documents.PrivateKeyStore
}

func openDocuments(keyStore documents.KeyStore) (*store, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}

	return openDocumentsIn(filepath.Join(configDir, metadata.StorageDirectoryName), keyStore)
}

func openDocumentsIn(dir string, keyStore documents.KeyStore) (*store, error) {
	profile, err := documents.OpenProfileDocument(dir)
	if err != nil {
		return nil, err
	}

	trustedPeers, err := documents.OpenTrustedPeersDocument(dir)
	if err != nil {
		return nil, err
	}

	settings, err := documents.OpenSettingsDocument(dir)
	if err != nil {
		return nil, err
	}

	transferHistory, err := documents.OpenTransferHistoryDocument(dir)
	if err != nil {
		return nil, err
	}

	keys, err := documents.OpenPrivateKeyStore(dir, keyStore)
	if err != nil {
		return nil, fmt.Errorf("configure %s: %w", metadata.KeyStoreEnvVar, err)
	}

	return &store{
		Profile:         profile,
		TrustedPeers:    trustedPeers,
		Settings:        settings,
		TransferHistory: transferHistory,
		privateKey:      keys,
	}, nil
}

func (n *P2PNode) GetSettings() (*documents.SettingsDocument, error) {
	return n.settingsDocument.Read()
}

// UpdateSettings runs update while holding the settings document lock.
func (n *P2PNode) UpdateSettings(update storage.DocumentUpdateFunc[documents.SettingsDocument]) error {
	return n.settingsDocument.Update(update)
}
