package node

import (
	"airlink/internal/metadata"
	"airlink/internal/storage"
	"time"
)

type IdentityDocument struct {
	NodeId      NodeId    `json:"node_id"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

type documents struct {
	identity *storage.Document[IdentityDocument]
}

func openDocuments() (*documents, error) {
	identity, err := storage.OpenDocument(
		metadata.IdentityDocumentName,
		&storage.JSONCodec[IdentityDocument]{Version: metadata.IdentityDocumentVersion},
		nil,
	)
	if err != nil {
		return nil, err
	}

	return &documents{
		identity: identity,
	}, nil
}
