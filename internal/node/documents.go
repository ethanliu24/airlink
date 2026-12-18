package node

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/storage"

	"github.com/adrg/xdg"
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

type SettingsDocument struct {
	// if enabled, don't ask user to accept file or not if peer is trusted
	AutoAcceptTrustedPeers bool `json:"auto_accept_trusted_peers"`

	// the default location to download files
	DefaultDownloadLocation string `json:"default_download_location"`

	// if enabled, download to default location without asking user for location
	DownloadToDefaultLocation bool `json:"download_to_default_location"`

	// what to do when received file has duplicate in destination
	DuplicateFileAction file.WriterCommitMode `json:"duplicate_file_action"`

	// if enabled, then can be discovered by peers
	VisibleOnNetwork bool `json:"visible_on_network"`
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

func newSettingsDocument() *SettingsDocument {
	return &SettingsDocument{
		AutoAcceptTrustedPeers:    true,
		DefaultDownloadLocation:   xdg.UserDirs.Download,
		DownloadToDefaultLocation: true,
		DuplicateFileAction:       file.WriteCommitRaise, // ask user
		VisibleOnNetwork:          true,
	}
}

type documents struct {
	profile      *storage.Document[ProfileDocument]
	privateKey   privateKeyStore
	trustedPeers *storage.Document[TrustedPeersDocument]
	settings     *storage.Document[SettingsDocument]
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
		return nil, fmt.Errorf("open node profile document: %w", err)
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

	settings, err := storage.OpenDocumentIn(
		dir,
		metadata.SettingsDocumentName,
		&storage.JSONCodec[SettingsDocument]{Version: metadata.SettingsDocumentVersion},
		newSettingsDocument(),
	)

	if err != nil {
		return nil, fmt.Errorf("open settings document: %w", err)
	}

	return &documents{
		profile:      profile,
		privateKey:   privateKey,
		trustedPeers: trustedPeers,
		settings:     settings,
	}, nil
}
