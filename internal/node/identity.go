package node

import (
	"airlink/internal/documents"
	"airlink/internal/security"
	"errors"
	"fmt"
	"os"
)

func (n *P2PNode) NodeID() NodeId {
	return n.nodeId
}

type IdentityPart string

const (
	IdentityProfile    IdentityPart = "profile"
	IdentityPrivateKey IdentityPart = "private key"
)

type IncompleteIdentityError struct {
	Missing IdentityPart
	Backend documents.KeyStore
	cause   error
}

func (e *IncompleteIdentityError) Error() string {
	return fmt.Sprintf("incomplete identity: missing %s", e.Missing)
}

func (e *IncompleteIdentityError) Unwrap() error {
	return e.cause
}

// LoadOrCreateIdentityIn opens a profile without starting networking.
func LoadOrCreateIdentityIn(dir string, keyStore documents.KeyStore) (*documents.ProfileDocument, *security.Identity, error) {
	docs, err := openDocumentsIn(dir, keyStore)
	if err != nil {
		return nil, nil, err
	}
	return docs.LoadOrCreateIdentity()
}

func (d *store) LoadOrCreateIdentity() (*documents.ProfileDocument, *security.Identity, error) {
	profile, profileErr := d.Profile.Read()
	if profileErr != nil && !errors.Is(profileErr, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("read node profile: %w", profileErr)
	}

	identity, keyErr := d.privateKey.Load()
	if keyErr != nil && !errors.Is(keyErr, documents.ErrPrivateKeyNotFound) {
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

	profile, err := documents.NewProfileDocument()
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

func (d *store) rollbackProfile(profile *documents.ProfileDocument, identity *security.Identity) error {
	// Verification or cleanup can fail after the key was committed.
	saved, err := d.privateKey.Load()
	if err != nil && !errors.Is(err, documents.ErrPrivateKeyNotFound) {
		return fmt.Errorf("kept profile because key state is unknown: %w", err)
	}
	if err == nil && saved.Fingerprint() == identity.Fingerprint() {
		return nil
	}
	if err := d.Profile.DeleteIf(func(current *documents.ProfileDocument) bool {
		return *current == *profile
	}); err != nil {
		return fmt.Errorf("roll back node profile: %w", err)
	}
	return nil
}
