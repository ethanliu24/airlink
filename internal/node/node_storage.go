package node

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"airlink/internal/metadata"
	"airlink/internal/storage"
)

type ProfileDocument struct {
	NodeId      NodeId    `json:"node_id"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

type documents struct {
	profile    *storage.Document[ProfileDocument]
	privateKey privateKeyStore
}

func openDocuments(keyStore string) (*documents, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}

	return openDocumentsIn(filepath.Join(configDir, metadata.StorageDirectoryName), keyStore)
}

func openDocumentsIn(dir, keyStore string) (*documents, error) {
	profile, err := storage.OpenDocumentIn(
		dir,
		metadata.IdentityDocumentName,
		&storage.JSONCodec[ProfileDocument]{Version: metadata.IdentityDocumentVersion},
		nil,
	)

	if err != nil {
		return nil, err
	}

	privateKey, err := openPrivateKeyStore(dir, keyStore)
	if err != nil {
		return nil, fmt.Errorf("configure AIRLINK_KEY_STORE: %w", err)
	}

	return &documents{
		profile:    profile,
		privateKey: privateKey,
	}, nil
}
