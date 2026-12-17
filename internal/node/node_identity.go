package node

import (
	"airlink/internal/metadata"
	"airlink/internal/security"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
)

func generateNodeId() (metadata.PeerId, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}

	return metadata.PeerId(id.String()), nil
}

func (n *P2PNode) NodeID() NodeId {
	return n.nodeId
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

// LoadOrCreateIdentityIn opens a profile without starting networking.
func LoadOrCreateIdentityIn(dir, keyStore string) (*ProfileDocument, *security.Identity, error) {
	docs, err := openDocumentsIn(dir, keyStore)
	if err != nil {
		return nil, nil, err
	}
	return docs.loadOrCreateIdentity()
}

func (d *documents) loadOrCreateIdentity() (*ProfileDocument, *security.Identity, error) {
	profile, profileErr := d.profile.Read()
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
		return nil, nil, fmt.Errorf("node profile exists without a private key: %w", keyErr)
	case keyErr == nil:
		return nil, nil, fmt.Errorf("private key exists without a node profile: %w", profileErr)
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
	if err := d.profile.Create(profile); err != nil {
		return nil, nil, fmt.Errorf("create node profile: %w", err)
	}

	if err := d.privateKey.Save(identity); err != nil {
		return nil, nil, errors.Join(fmt.Errorf("save private key: %w", err), d.rollbackProfile(profile, identity))
	}

	return profile, identity, nil
}

func (d *documents) rollbackProfile(profile *ProfileDocument, identity *security.Identity) error {
	// Verification or cleanup can fail after the key was committed.
	saved, err := d.privateKey.Load()
	if err != nil && !errors.Is(err, ErrPrivateKeyNotFound) {
		return fmt.Errorf("kept profile because key state is unknown: %w", err)
	}
	if err == nil && saved.Fingerprint() == identity.Fingerprint() {
		return nil
	}
	if err := d.profile.DeleteIf(func(current *ProfileDocument) bool {
		return *current == *profile
	}); err != nil {
		return fmt.Errorf("roll back node profile: %w", err)
	}
	return nil
}
