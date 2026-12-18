package documents

import (
	"fmt"
	"os"
	"strings"
	"time"

	"airlink/internal/metadata"
	"airlink/internal/storage"

	"github.com/google/uuid"
)

type ProfileDocument struct {
	NodeId      metadata.PeerId `json:"node_id"`
	DisplayName string          `json:"display_name"`
	CreatedAt   time.Time       `json:"created_at"`
}

func NewProfileDocument() (*ProfileDocument, error) {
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

func generateNodeId() (metadata.PeerId, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}

	return metadata.PeerId(id.String()), nil
}

func defaultDisplayName() (string, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("get hostname: %w", err)
	}
	return displayNameFromHostname(hostname)
}

func displayNameFromHostname(hostname string) (string, error) {
	displayName := strings.TrimSuffix(hostname, ".")
	displayName = strings.TrimSuffix(displayName, ".local")
	if strings.TrimSpace(displayName) == "" {
		return "", fmt.Errorf("empty hostname for display name")
	}

	return displayName, nil
}

func OpenProfileDocument(dir string) (*storage.Document[ProfileDocument], error) {
	profile, err := storage.OpenDocumentIn(
		dir,
		metadata.IdentityDocumentName,
		&storage.JSONCodec[ProfileDocument]{Version: metadata.IdentityDocumentVersion},
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("open node profile document: %w", err)
	}

	return profile, nil
}
