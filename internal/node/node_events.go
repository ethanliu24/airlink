package node

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"time"
)

// For node level events
var errPeerAlreadyTrusted = errors.New("peer already trusted")

func (n *P2PNode) nodeEventHandler() event.EventHandlerFunc {
	return func(e event.Event) error {
		switch e.Name() {
		case transfer.ReceiveTransferCompletedEvtName:
			payload, ok := e.Payload().(*transfer.ReceiveTransferCompletedPayload)
			if !ok || payload == nil {
				return fmt.Errorf("invalid receive completion payload")
			}

			result, ok := payload.Result.(*transfer.ReceiveResult)
			if !ok || result == nil {
				return fmt.Errorf("invalid receive completion result")
			}

			if result.Err != nil || !result.Response.GetAccepted() || result.AcceptDecision != transfer.TransferAcceptAndTrust {
				return nil
			}

			peer := payload.Peer
			if peer == nil || peer.PeerID() == "" {
				return errors.New("missing peer identity")
			}

			id := peer.PeerID()
			fingerprint := peer.Fingerprint()
			encodedFingerprint := hex.EncodeToString(fingerprint[:])
			doc := n.trustedPeersDocument
			err := doc.Update(func(data *TrustedPeersDocument) error {
				if data.Peers == nil {
					data.Peers = make(map[metadata.PeerId]TrustedPeer)
					if doc.DefaultValue != nil {
						maps.Copy(data.Peers, doc.DefaultValue.Peers)
					}
				}

				if existing, ok := data.Peers[id]; ok {
					if existing.Fingerprint != encodedFingerprint {
						return fmt.Errorf("fingerprint changed for trusted peer %q", id)
					}

					return errPeerAlreadyTrusted
				}

				data.Peers[id] = TrustedPeer{
					Fingerprint: encodedFingerprint,
					TrustedAt:   time.Now().UTC(),
				}

				return nil
			})

			if err == errPeerAlreadyTrusted {
				return nil
			}

			return err
		}

		return nil
	}
}

// RegisterEventHandler registers a callback that must return promptly.
// The callback must not synchronously call Cleanup.
func (n *P2PNode) RegisterEventHandler(handler event.EventHandlerFunc) error {
	return n.appEventManager.RegisterEventHandler(handler)
}

func (n *P2PNode) SubmitTransferAcceptDecision(id transfer.TransferId, decision transfer.TransferAcceptDecision) error {
	return n.transferManager.SubmitTransferAcceptDecision(id, decision)
}

func (n *P2PNode) SubmitDownloadDestination(id transfer.TransferId, destination string) error {
	return n.transferManager.SubmitDownloadDestination(id, destination)
}

func (n *P2PNode) SubmitDuplicatedDestinationHandling(id transfer.TransferId, mode file.WriterCommitMode) error {
	return n.transferManager.SubmitDuplicatedDestinationHandling(id, mode)
}

func (n *P2PNode) CancelReceive(id transfer.TransferId) error {
	return n.transferManager.CancelReceive(id)
}
