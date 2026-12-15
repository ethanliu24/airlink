package node

import (
	"airlink/internal/metadata"
	"airlink/internal/storage"
	"encoding/pem"
	"time"
)

type IdentityDocument struct {
	NodeId      NodeId    `json:"node_id"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

type documents struct {
	identity   *storage.Document[IdentityDocument]
	privateKey *storage.Document[pem.Block]
}

func openDocuments() (*documents, error) {
	var identity *storage.Document[IdentityDocument]
	if identityDoc, err := storage.OpenDocument(
		metadata.IdentityDocumentName,
		&storage.JSONCodec[IdentityDocument]{Version: metadata.IdentityDocumentVersion},
		nil,
	); err != nil {
		identity = identityDoc
		return nil, err
	}

	var privateKey *storage.Document[pem.Block]
	if privateKeyDoc, err := storage.OpenDocument(
		metadata.PrivateKeyDocumentName,
		&storage.PEMCodec{},
		nil,
	); err != nil {
		privateKey = privateKeyDoc
		return nil, err
	}

	return &documents{
		identity:   identity,
		privateKey: privateKey,
	}, nil
}
