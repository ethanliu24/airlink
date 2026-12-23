package node

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"time"
)

var errPeerAlreadyTrusted = errors.New("peer already trusted")

func (n *P2PNode) nodeEventHandler() event.EventHandlerFunc {
	return func(e event.Event) error {
		var finished transfer.TransferFinishedPayload
		var cause error

		switch e.Name() {
		case transfer.SendTransferCompletedEvtName:
			payload, ok := e.Payload().(*transfer.SendTransferCompletedPayload)
			if !ok || payload == nil || payload.TransferId == "" || payload.Outcome == "" || payload.Code == "" {
				return errors.New("invalid send completion payload")
			}

			result, ok := payload.Result.(*transfer.SendResult)
			if !ok || result == nil {
				return errors.New("invalid send completion result")
			}

			cause = result.Err
			finished.TransferId = payload.TransferId
			finished.Direction = transfer.TransferSend
			finished.Outcome, finished.Code = payload.Outcome, payload.Code
		case transfer.ReceiveTransferCompletedEvtName:
			payload, ok := e.Payload().(*transfer.ReceiveTransferCompletedPayload)
			if !ok || payload == nil || payload.TransferId == "" {
				return errors.New("invalid receive completion payload")
			}

			result, ok := payload.Result.(*transfer.ReceiveResult)
			if !ok || result == nil {
				return errors.New("invalid receive completion result")
			}

			cause = result.Err
			if cause == nil && result.Response == nil {
				cause = errors.New("missing transfer response")
			}

			finished.TransferId = payload.TransferId
			finished.Direction = transfer.TransferReceive
			finished.Outcome, finished.Code = transfer.ClassifyTransferOutcome(result.Response.GetAccepted(), cause)
			if finished.Outcome == transfer.TransferSucceeded && result.AcceptDecision == transfer.TransferAcceptAndTrust {
				if err := n.saveTransferTrust(payload.Peer); err != nil {
					finished.WarningCode = transfer.TrustSaveFailedWarningCode
					cause = err
				}
			}
		default:
			return nil
		}

		return n.publishTransferFinished(&finished, cause)
	}
}

func (n *P2PNode) saveTransferTrust(peer *security.PeerIdentity) error {
	if peer == nil || peer.PeerID() == "" {
		return errors.New("missing peer identity")
	}

	id := peer.PeerID()
	fingerprint := peer.Fingerprint()
	encodedFingerprint := hex.EncodeToString(fingerprint[:])
	doc := n.trustedPeersDocument
	err := doc.Update(func(data *documents.TrustedPeersDocument) error {
		if data.Peers == nil {
			data.Peers = make(map[metadata.PeerId]documents.TrustedPeer)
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

		data.Peers[id] = documents.TrustedPeer{
			Fingerprint: encodedFingerprint,
			TrustedAt:   time.Now().UTC(),
		}

		return nil
	})
	if errors.Is(err, errPeerAlreadyTrusted) {
		return nil
	}

	return err
}
