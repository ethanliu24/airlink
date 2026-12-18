package documents

import (
	"encoding/hex"
	"fmt"
	"time"

	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"

	"github.com/google/uuid"
)

type TrustedPeersDocument struct {
	Peers map[metadata.PeerId]TrustedPeer `json:"peers"`
}

type TrustedPeer struct {
	Fingerprint string    `json:"fingerprint"`
	TrustedAt   time.Time `json:"trusted_at"`
}

func OpenTrustedPeersDocument(dir string) (*storage.Document[TrustedPeersDocument], error) {
	trustedPeers, err := storage.OpenDocumentIn(
		dir,
		metadata.TrustedPeersDocumentName,
		&storage.JSONCodec[TrustedPeersDocument]{Version: metadata.TrustedPeersDocumentVersion},
		&TrustedPeersDocument{Peers: make(map[metadata.PeerId]TrustedPeer)},
	)
	if err != nil {
		return nil, fmt.Errorf("open trusted peers document: %w", err)
	}

	return trustedPeers, nil
}

func CheckPeerTrust(doc *storage.Document[TrustedPeersDocument], peer *security.PeerIdentity) (bool, error) {
	trusted, err := doc.Read()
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
