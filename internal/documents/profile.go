package documents

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"

	"github.com/google/uuid"
)

type ProfileDocument struct {
	NodeId      metadata.PeerId `json:"node_id"`
	DisplayName string          `json:"display_name"`
	CreatedAt   time.Time       `json:"created_at"`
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

func openProfileDocument(dir string) (*storage.Document[ProfileDocument], error) {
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

type IdentityPart string

const (
	IdentityProfile    IdentityPart = "profile"
	IdentityPrivateKey IdentityPart = "private key"
)

type IncompleteIdentityError struct {
	Missing IdentityPart
	Backend string
	cause   error
}

func (e *IncompleteIdentityError) Error() string {
	return fmt.Sprintf("incomplete identity: missing %s", e.Missing)
}

func (e *IncompleteIdentityError) Unwrap() error {
	return e.cause
}

// LoadOrCreateIdentityIn opens a profile without starting networking.
func LoadOrCreateIdentityIn(dir, keyStore string) (*ProfileDocument, *security.Identity, error) {
	docs, err := OpenDocumentsIn(dir, keyStore)
	if err != nil {
		return nil, nil, err
	}
	return docs.LoadOrCreateIdentity()
}

func (d *Store) LoadOrCreateIdentity() (*ProfileDocument, *security.Identity, error) {
	profile, profileErr := d.Profile.Read()
	if profileErr != nil && !errors.Is(profileErr, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("read node profile: %w", profileErr)
	}

	identity, keyErr := d.privateKey.Load()
	if keyErr != nil && !errors.Is(keyErr, ErrPrivateKeyNotFound) {
		return nil, nil, fmt.Errorf("load private key: %w", keyErr)
	}

	switch {
	case profileErr == nil && keyErr == nil:
		return profile, identity, nil
	case profileErr == nil:
		return nil, nil, &IncompleteIdentityError{
			Missing: IdentityPrivateKey,
			Backend: d.privateKey.Backend(),
			cause:   keyErr,
		}
	case keyErr == nil:
		return nil, nil, &IncompleteIdentityError{
			Missing: IdentityProfile,
			Backend: d.privateKey.Backend(),
			cause:   profileErr,
		}
	}

	profile, err := newProfileDocument()
	if err != nil {
		return nil, nil, err
	}

	identity, err = security.GenerateIdentity()
	if err != nil {
		return nil, nil, err
	}

	// Only the process that creates the profile may save a key or roll back.
	if err := d.Profile.Create(profile); err != nil {
		return nil, nil, fmt.Errorf("create node profile: %w", err)
	}

	if err := d.privateKey.Save(identity); err != nil {
		return nil, nil, errors.Join(fmt.Errorf("save private key: %w", err), d.rollbackProfile(profile, identity))
	}

	return profile, identity, nil
}

func (d *Store) rollbackProfile(profile *ProfileDocument, identity *security.Identity) error {
	// Verification or cleanup can fail after the key was committed.
	saved, err := d.privateKey.Load()
	if err != nil && !errors.Is(err, ErrPrivateKeyNotFound) {
		return fmt.Errorf("kept profile because key state is unknown: %w", err)
	}
	if err == nil && saved.Fingerprint() == identity.Fingerprint() {
		return nil
	}
	if err := d.Profile.DeleteIf(func(current *ProfileDocument) bool {
		return *current == *profile
	}); err != nil {
		return fmt.Errorf("roll back node profile: %w", err)
	}
	return nil
}
