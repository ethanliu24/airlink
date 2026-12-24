package documents

import (
	"fmt"
	"time"

	"airlink/internal/metadata"
	"airlink/internal/storage"
)

type TransferHistoryDocument struct {
	Entries []TransferHistoryEntry `json:"entries"`
}

type TransferHistoryEntry struct {
	TransferId      metadata.TransferId          `json:"transfer_id"`
	Direction       metadata.TransferDirection   `json:"direction"`
	Outcome         metadata.TransferOutcome     `json:"outcome"`
	Code            metadata.TransferCode        `json:"code"`
	WarningCode     metadata.TransferWarningCode `json:"warning_code,omitempty"`
	Filename        string                       `json:"filename,omitempty"`
	SizeBytes       *uint64                      `json:"size_bytes,omitempty"`
	PeerId          metadata.PeerId              `json:"peer_id,omitempty"`
	PeerName        string                       `json:"peer_name,omitempty"`
	DestinationPath string                       `json:"destination_path,omitempty"`
	StartedAt       time.Time                    `json:"started_at"`
	FinishedAt      *time.Time                   `json:"finished_at,omitempty"`
}

func newTransferHistoryDocument() *TransferHistoryDocument {
	return &TransferHistoryDocument{
		Entries: make([]TransferHistoryEntry, 0),
	}
}

func OpenTransferHistoryDocument(dir string) (*storage.Document[TransferHistoryDocument], error) {
	history, err := storage.OpenDocumentIn(
		dir,
		metadata.TransferHistoryDocumentName,
		&storage.JSONCodec[TransferHistoryDocument]{Version: metadata.TransferHistoryVersion},
		newTransferHistoryDocument(),
	)

	if err != nil {
		return nil, fmt.Errorf("open transfer history document: %w", err)
	}

	return history, nil
}
