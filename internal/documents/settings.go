package documents

import (
	"fmt"

	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/storage"

	"github.com/adrg/xdg"
)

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

func openSettingsDocument(dir string) (*storage.Document[SettingsDocument], error) {
	settings, err := storage.OpenDocumentIn(
		dir,
		metadata.SettingsDocumentName,
		&storage.JSONCodec[SettingsDocument]{Version: metadata.SettingsDocumentVersion},
		newSettingsDocument(),
	)
	if err != nil {
		return nil, fmt.Errorf("open settings document: %w", err)
	}

	return settings, nil
}
