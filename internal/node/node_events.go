package node

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"time"

	"github.com/quic-go/quic-go"
)

var errPeerAlreadyTrusted = errors.New("peer already trusted")

func (n *P2PNode) nodeEventHandler() event.EventHandlerFunc {
	return func(e event.Event) error {
		var finished transfer.TransferFinishedPayload
		var cause error

		switch e.Name() {
		case transfer.SendTransferCompletedEvtName:
			payload, ok := e.Payload().(*transfer.SendTransferCompletedPayload)
			if !ok || payload == nil || payload.TransferId == "" {
				return errors.New("invalid send completion payload")
			}

			result, ok := payload.Result.(*transfer.SendResult)
			if !ok || result == nil {
				return errors.New("invalid send completion result")
			}

			cause = result.Err
			finished.TransferId = payload.TransferId
			finished.Direction = transfer.TransferSend
			finished.Outcome, finished.Code = transferOutcome(result.Accepted, cause)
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
			finished.Outcome, finished.Code = transferOutcome(result.Response.GetAccepted(), cause)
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

func transferOutcome(accepted bool, err error) (transfer.TransferOutcome, string) {
	_, idleTimeout := errors.AsType[*quic.IdleTimeoutError](err)
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), idleTimeout:
		return transfer.TransferTimedOut, "transfer_timed_out"
	case errors.Is(err, context.Canceled):
		return transfer.TransferCanceled, "transfer_canceled"
	case err != nil:
		return transfer.TransferFailed, "transfer_failed"
	case accepted:
		return transfer.TransferSucceeded, "transfer_succeeded"
	default:
		return transfer.TransferDeclined, "transfer_declined"
	}
}

func (n *P2PNode) publishTransferFinished(finished *transfer.TransferFinishedPayload, cause error) error {
	fields := []slog.Attr{
		slog.String("transfer_id", finished.TransferId),
		slog.String("direction", string(finished.Direction)),
		slog.String("outcome", string(finished.Outcome)),
	}

	if finished.WarningCode != "" {
		fields = append(fields, slog.String("warning_code", finished.WarningCode))
	}

	if finished.Outcome == transfer.TransferFailed || finished.Outcome == transfer.TransferTimedOut || finished.WarningCode != "" {
		logging.Failure(n.logger, slog.LevelWarn, "Transfer finished", "finish_transfer", finished.Code, cause, fields...)
	} else {
		fields = append(fields, slog.String("op", "finish_transfer"), slog.String("code", finished.Code))
		n.logger.LogAttrs(context.Background(), slog.LevelInfo, "Transfer finished", fields...)
	}

	outcomeEvent, err := event.NewEvent(transfer.TransferFinishedEvtName, finished)
	if err != nil {
		return fmt.Errorf("create transfer outcome: %w", err)
	}

	if err := n.appEventManager.EmitEvent(outcomeEvent); err != nil {
		if errors.Is(err, event.ErrManagerClosed) {
			return nil
		}

		return fmt.Errorf("publish transfer outcome: %w", err)
	}

	if finished.Outcome == transfer.TransferTimedOut {
		timeoutEvent, err := event.NewEvent(transfer.TransferTimedOutEvtName, &transfer.TransferTimedOutPayload{
			TransferId: finished.TransferId,
			Message:    string(finished.Direction) + " transfer timed out",
		})
		if err != nil {
			return fmt.Errorf("create transfer timeout advisory: %w", err)
		}

		if err := n.appEventManager.EmitEvent(timeoutEvent); err != nil && !errors.Is(err, event.ErrManagerClosed) {
			return fmt.Errorf("publish transfer timeout advisory: %w", err)
		}
	}

	return nil
}

func (n *P2PNode) saveTransferTrust(peer *security.PeerIdentity) error {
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
	if errors.Is(err, errPeerAlreadyTrusted) {
		return nil
	}

	return err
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
