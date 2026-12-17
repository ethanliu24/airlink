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

type TrustedPeersDocument struct {
	Peers map[metadata.PeerId]TrustedPeer `json:"peers"`
}

type TrustedPeer struct {
	Fingerprint string    `json:"fingerprint"`
	TrustedAt   time.Time `json:"trusted_at"`
}

func newProfileDocument() (*ProfileDocument, error) {
	displayName, err := defaultDisplayName()
	if err != nil {
		return nil, err
	}

	id, err := generateNodeId()
	if err != nil {
		return nil, err
	}

	return &ProfileDocument{
		NodeId:      id,
		DisplayName: displayName,
		CreatedAt:   time.Now().UTC(),
	}, nil
}

type documents struct {
	profile      *storage.Document[ProfileDocument]
	privateKey   privateKeyStore
	trustedPeers *storage.Document[TrustedPeersDocument]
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
		return nil, fmt.Errorf("configure %s: %w", metadata.KeyStoreEnvVar, err)
	}

	trustedPeers, err := storage.OpenDocumentIn(
		dir,
		metadata.TrustedPeersDocumentName,
		&storage.JSONCodec[TrustedPeersDocument]{Version: metadata.TrustedPeersDocumentVersion},
		&TrustedPeersDocument{Peers: make(map[metadata.PeerId]TrustedPeer)},
	)

	if err != nil {
		return nil, fmt.Errorf("open trusted peers document: %w", err)
	}

	return &documents{
		profile:      profile,
		privateKey:   privateKey,
		trustedPeers: trustedPeers,
	}, nil
}
