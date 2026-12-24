package node

import (
	"airlink/internal/event"
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const (
	ReceivingUnavailableEvtName = "receiving.unavailable"
	PeerTrustWarningEvtName     = "peer.trust_warning"

	trustWarningInterval = time.Minute
	maxTrustWarnings     = 256
)

type ReceivingUnavailablePayload struct {
	Code string
}

type PeerTrustWarningPayload struct {
	PeerId NodeId
	Code   string
}

func (n *P2PNode) receivingUnavailable(cause error) {
	n.lifecycleMu.Lock()
	if n.closing || !n.listening {
		n.lifecycleMu.Unlock()
		return
	}
	n.listening = false
	n.lifecycleMu.Unlock()

	const code = "listener_accept_failed"
	logging.Failure(n.logger, slog.LevelError, "Receiving is unavailable", "receive", code, cause)
	n.emitRuntimeEvent(ReceivingUnavailableEvtName, &ReceivingUnavailablePayload{Code: code})
}

func (n *P2PNode) peerTrustChanged(id NodeId) {
	if !n.allowTrustWarning(id, time.Now()) {
		return
	}

	const code = "peer_fingerprint_changed"
	logging.Failure(n.logger, slog.LevelWarn, "Trusted peer fingerprint changed",
		"check_peer_trust", code, &security.PeerFingerprintChangedError{PeerId: id})
	n.emitRuntimeEvent(PeerTrustWarningEvtName, &PeerTrustWarningPayload{PeerId: id, Code: code})
}

func (n *P2PNode) allowTrustWarning(id NodeId, now time.Time) bool {
	n.lifecycleMu.Lock()
	defer n.lifecycleMu.Unlock()

	if n.closing || now.Before(n.trustWarnings[id]) {
		return false
	}

	var oldest NodeId
	var oldestUntil time.Time
	for peer, until := range n.trustWarnings {
		if !now.Before(until) {
			delete(n.trustWarnings, peer)
		} else if oldestUntil.IsZero() || until.Before(oldestUntil) {
			oldest, oldestUntil = peer, until
		}
	}

	if len(n.trustWarnings) >= maxTrustWarnings {
		delete(n.trustWarnings, oldest)
	}

	n.trustWarnings[id] = now.Add(trustWarningInterval)

	return true
}

func (n *P2PNode) emitRuntimeEvent(name string, payload any) {
	e, err := event.NewEvent(name, payload)
	if err == nil {
		err = n.appEventManager.EmitEvent(e)
	}

	if err != nil && !errors.Is(err, event.ErrManagerClosed) {
		logging.Failure(n.logger, slog.LevelError, "Could not publish runtime event",
			"emit_runtime_event", "runtime_event_delivery_failed", err, slog.String("event", name))
	}
}

// RegisterEventHandler registers a callback that must return promptly.
// The callback must not synchronously call Cleanup.
func (n *P2PNode) RegisterEventHandler(handler event.EventHandlerFunc) error {
	return n.appEventManager.RegisterEventHandler(handler)
}

func (n *P2PNode) publishTransferFinished(finished *transfer.TransferFinishedPayload, cause error) error {
	fields := []slog.Attr{
		slog.String("transfer_id", finished.TransferId),
		slog.String("direction", string(finished.Direction)),
		slog.String("outcome", string(finished.Outcome)),
	}

	if finished.WarningCode != "" {
		fields = append(fields, slog.String("warning_code", string(finished.WarningCode)))
	}

	if finished.Outcome == metadata.TransferFailed || finished.Outcome == metadata.TransferTimedOut || finished.WarningCode != "" {
		logging.Failure(n.logger, slog.LevelWarn, "Transfer finished", "finish_transfer", string(finished.Code), cause, fields...)
	} else {
		fields = append(fields, slog.String("op", "finish_transfer"), slog.String("code", string(finished.Code)))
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

	if finished.Outcome == metadata.TransferTimedOut {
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
