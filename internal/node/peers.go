package node

import (
	"airlink/internal/documents"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

var errPeerNotTrusted = errors.New("peer is not in the trusted peers document")

func (n *P2PNode) ForgetPeer(peerID NodeId) (bool, error) {
	id, err := uuid.Parse(peerID)
	if err != nil {
		return false, fmt.Errorf("invalid peer ID %q: %w", peerID, err)
	}

	err = n.trustedPeersDocument.Update(func(data *documents.TrustedPeersDocument) error {
		removed := false
		for savedID := range data.Peers {
			savedUUID, err := uuid.Parse(savedID)
			if err == nil && savedUUID == id {
				delete(data.Peers, savedID)
				removed = true
			}
		}

		if !removed {
			return errPeerNotTrusted
		}

		return nil
	})

	if err == errPeerNotTrusted {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("forget trusted peer %q: %w", id, err)
	}

	return true, nil
}
