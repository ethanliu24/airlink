package node

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"

	"github.com/google/uuid"
)

type ProfileDocument struct {
	NodeId      NodeId    `json:"node_id"`
	DisplayName string    `json:"display_name"`
	CreatedAt   time.Time `json:"created_at"`
}

type TrustedPeersDocument struct {
	Peers map[metadata.PeerId]TrustedPeer `json:"peers"`
}

type TrustedPeer struct {
	Fingerprint string    `json:"fingerprint"`
	TrustedAt   time.Time `json:"trusted_at"`
}

type documents struct {
	profile      *storage.Document[ProfileDocument]
	privateKey   privateKeyStore
	trustedPeers *storage.Document[TrustedPeersDocument]
}

func (d *documents) checkPeerTrust(peer *security.PeerIdentity) error {
	trusted, err := d.trustedPeers.Read()
	if err != nil {
		return fmt.Errorf("read trusted peers: %w", err)
	}

	id := peer.PeerID()
	fingerprint := peer.Fingerprint()
	encodedFingerprint := hex.EncodeToString(fingerprint[:])
	for savedID, saved := range trusted.Peers {
		if savedID != id {
			// Earlier versions could save a UUID using its original spelling.
			savedUUID, err := uuid.Parse(savedID)
			if err != nil || savedUUID.String() != id {
				continue
			}
		}
		if saved.Fingerprint != encodedFingerprint {
			return fmt.Errorf("fingerprint changed for trusted peer %q", id)
		}
	}
	return nil
}

func openDocuments(keyStore string) (*documents, error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}

	return openDocumentsIn(filepath.Join(configDir, metadata.StorageDirectoryName), keyStore)
}

func openDocumentsIn(dir, keyStore string) (*documents, error) {
	profile, err := storage.OpenDocumentIn(
		dir,
		metadata.IdentityDocumentName,
		&storage.JSONCodec[ProfileDocument]{Version: metadata.IdentityDocumentVersion},
		nil,
	)

	if err != nil {
		return nil, err
	}

	privateKey, err := openPrivateKeyStore(dir, keyStore)
	if err != nil {
		return nil, fmt.Errorf("configure AIRLINK_KEY_STORE: %w", err)
	}

	trustedPeers, err := storage.OpenDocumentIn(
		dir,
		metadata.TrustedPeersDocumentName,
		&storage.JSONCodec[TrustedPeersDocument]{Version: metadata.TrustedPeersDocumentVersion},
		&TrustedPeersDocument{Peers: make(map[metadata.PeerId]TrustedPeer)},
	)

	if err != nil {
		return nil, fmt.Errorf("open trusted peers document: %w", err)
	}

	return &documents{
		profile:      profile,
		privateKey:   privateKey,
		trustedPeers: trustedPeers,
	}, nil
}
