package node

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"
)

func newProfileDocument() (*storage.ProfileDocument, error) {
	displayName, err := defaultDisplayName()
	if err != nil {
		return nil, err
	}

	id, err := generateNodeId()
	if err != nil {
		return nil, err
	}

	return &storage.ProfileDocument{
		NodeId:      id,
		DisplayName: displayName,
		CreatedAt:   time.Now().UTC(),
	}, nil
}

type documents struct {
	*storage.Store
	privateKey security.PrivateKeyStore
}

func openDocuments(keyStore string) (*documents, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}
	return openDocumentsIn(filepath.Join(configDir, metadata.StorageDirectoryName), keyStore)
}

func openDocumentsIn(dir, keyStore string) (*documents, error) {
	docs, err := storage.OpenDocumentsIn(dir)
	if err != nil {
		return nil, err
	}

	keys, err := security.OpenPrivateKeyStore(dir, keyStore)
	if err != nil {
		return nil, fmt.Errorf("configure %s: %w", metadata.KeyStoreEnvVar, err)
	}

	return &documents{Store: docs, privateKey: keys}, nil
}
