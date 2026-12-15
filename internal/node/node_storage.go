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

type IdentityDocument struct {
	NodeId      NodeId    `json:"node_id"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

type documents struct {
	identity   *storage.Document[IdentityDocument]
	privateKey security.PrivateKeyStore
}

func openDocuments() (*documents, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}
	dir := filepath.Join(configDir, metadata.StorageDirectoryName)
	identity, err := storage.OpenDocumentIn(dir, metadata.IdentityDocumentName,
		&storage.JSONCodec[IdentityDocument]{Version: metadata.IdentityDocumentVersion}, nil)
	if err != nil {
		return nil, err
	}

	privateKey, err := security.OpenPrivateKeyStore(dir, os.Getenv("AIRLINK_KEY_STORE"))
	if err != nil {
		return nil, fmt.Errorf("configure AIRLINK_KEY_STORE: %w", err)
	}
	return &documents{identity: identity, privateKey: privateKey}, nil
}
