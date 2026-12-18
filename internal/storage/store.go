// This file is actual "instances" of a Document

package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"airlink/internal/file"
	"airlink/internal/metadata"

	"github.com/adrg/xdg"
)

type ProfileDocument struct {
	NodeId      metadata.PeerId `json:"node_id"`
	DisplayName string          `json:"display_name"`
	CreatedAt   time.Time       `json:"created_at"`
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

func newSettingsDocument() *SettingsDocument {
	return &SettingsDocument{
		AutoAcceptTrustedPeers:    true,
		DefaultDownloadLocation:   xdg.UserDirs.Download,
		DownloadToDefaultLocation: true,
		DuplicateFileAction:       file.WriteCommitRaise, // ask user
		VisibleOnNetwork:          true,
	}
}

// Store holds the shared handles for a profile directory.
type Store struct {
	Profile      *Document[ProfileDocument]
	TrustedPeers *Document[TrustedPeersDocument]
	Settings     *Document[SettingsDocument]
}

func OpenDocuments() (*Store, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}

	return OpenDocumentsIn(filepath.Join(configDir, metadata.StorageDirectoryName))
}

func OpenDocumentsIn(dir string) (*Store, error) {
	profile, err := OpenDocumentIn(
		dir,
		metadata.IdentityDocumentName,
		&JSONCodec[ProfileDocument]{Version: metadata.IdentityDocumentVersion},
		nil,
	)

	if err != nil {
		return nil, fmt.Errorf("open node profile document: %w", err)
	}

	trustedPeers, err := OpenDocumentIn(
		dir,
		metadata.TrustedPeersDocumentName,
		&JSONCodec[TrustedPeersDocument]{Version: metadata.TrustedPeersDocumentVersion},
		&TrustedPeersDocument{Peers: make(map[metadata.PeerId]TrustedPeer)},
	)

	if err != nil {
		return nil, fmt.Errorf("open trusted peers document: %w", err)
	}

	settings, err := OpenDocumentIn(
		dir,
		metadata.SettingsDocumentName,
		&JSONCodec[SettingsDocument]{Version: metadata.SettingsDocumentVersion},
		newSettingsDocument(),
	)

	if err != nil {
		return nil, fmt.Errorf("open settings document: %w", err)
	}

	return &Store{
		Profile:      profile,
		TrustedPeers: trustedPeers,
		Settings:     settings,
	}, nil
}
