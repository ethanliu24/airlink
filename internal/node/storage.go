package node

import (
	"airlink/internal/security"
	"airlink/internal/storage"
	"encoding/hex"
	"errors"
	"fmt"
	"os"

	"github.com/google/uuid"
)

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
func LoadOrCreateIdentityIn(dir, keyStore string) (*storage.ProfileDocument, *security.Identity, error) {
	docs, err := openDocumentsIn(dir, keyStore)
	if err != nil {
		return nil, nil, err
	}
	return docs.loadOrCreateIdentity()
}

func (d *documents) loadOrCreateIdentity() (*storage.ProfileDocument, *security.Identity, error) {
	profile, profileErr := d.Profile.Read()
	if profileErr != nil && !errors.Is(profileErr, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("read node profile: %w", profileErr)
	}

	identity, keyErr := d.privateKey.Load()
	if keyErr != nil && !errors.Is(keyErr, security.ErrPrivateKeyNotFound) {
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

func (d *documents) rollbackProfile(profile *storage.ProfileDocument, identity *security.Identity) error {
	// Verification or cleanup can fail after the key was committed.
	saved, err := d.privateKey.Load()
	if err != nil && !errors.Is(err, security.ErrPrivateKeyNotFound) {
		return fmt.Errorf("kept profile because key state is unknown: %w", err)
	}
	if err == nil && saved.Fingerprint() == identity.Fingerprint() {
		return nil
	}
	if err := d.Profile.DeleteIf(func(current *storage.ProfileDocument) bool {
		return *current == *profile
	}); err != nil {
		return fmt.Errorf("roll back node profile: %w", err)
	}
	return nil
}

func (d *documents) checkPeerTrust(peer *security.PeerIdentity) (bool, error) {
	trusted, err := d.TrustedPeers.Read()
	if err != nil {
		return false, fmt.Errorf("%w: %w", security.ErrPeerTrustLookup, err)
	}

	id := peer.PeerID()
	fingerprint := peer.Fingerprint()
	encodedFingerprint := hex.EncodeToString(fingerprint[:])
	matched := false
	for savedID, saved := range trusted.Peers {
		if savedID != id {
			// Earlier versions could save a UUID using its original spelling.
			savedUUID, err := uuid.Parse(savedID)
			if err != nil || savedUUID.String() != id {
				continue
			}
		}
		if saved.Fingerprint != encodedFingerprint {
			return false, &security.PeerFingerprintChangedError{PeerId: id}
		}
		matched = true
	}

	return matched, nil
}
