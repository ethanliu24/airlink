package node

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"airlink/internal/transfer/models"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nodeTestEventPayload struct {
	Message string `json:"message"`
}

func newTestPeerIdentity(t *testing.T, id metadata.PeerId) *security.PeerIdentity {
	t.Helper()
	identity, err := security.GenerateIdentity()
	require.NoError(t, err)
	peer, err := security.NewPeerIdentity(id, identity.TLSCertificate().Leaf)
	require.NoError(t, err)
	return peer
}

func newReceiveCompletedEvent(t *testing.T, peer *security.PeerIdentity, result transfer.TransferResult, outcome metadata.TransferOutcome) event.Event {
	t.Helper()
	completed, err := event.NewEvent(transfer.ReceiveTransferCompletedEvtName, &transfer.ReceiveTransferCompletedPayload{
		TransferId: "transfer-123",
		Result:     result,
		Peer:       peer,
		Outcome:    outcome,
		Code:       metadata.TransferCode("transfer_" + string(outcome)),
	})
	require.NoError(t, err)
	return completed
}

func collectAppEvents(t *testing.T, n *P2PNode) <-chan event.Event {
	t.Helper()

	events := make(chan event.Event, 8)
	require.NoError(t, n.RegisterEventHandler(func(e event.Event) error {
		events <- e
		return nil
	}))
	n.appEventManager.StartListening()
	t.Cleanup(n.appEventManager.CleanUp)

	return events
}

func nextAppEvent(t *testing.T, events <-chan event.Event) event.Event {
	t.Helper()

	select {
	case e := <-events:
		return e
	case <-time.After(nodeTestTimeout):
		t.Fatal("timed out waiting for app event")
		return nil
	}
}

func nextTransferOutcome(t *testing.T, events <-chan event.Event) *transfer.TransferFinishedPayload {
	t.Helper()

	e := nextAppEvent(t, events)
	require.Equal(t, transfer.TransferFinishedEvtName, e.Name())
	finished, ok := e.Payload().(*transfer.TransferFinishedPayload)
	require.True(t, ok)
	require.NotNil(t, finished)

	return finished
}

func TestNodeEventSavesTrustedPeer(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	docs, err := openDocumentsIn(dir, documents.KeyStoreFile)
	require.NoError(t, err)
	addr, err := createUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)
	node, err := newP2PNode(addr, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
	require.NoError(t, err)
	t.Cleanup(node.Cleanup)
	appEvents := collectAppEvents(t, node)
	node.nodeEventManager.StartListening()

	result := &transfer.ReceiveResult{
		Response:       &models.TransferResponse{Accepted: true},
		AcceptDecision: transfer.TransferAcceptAndTrust,
	}
	peer := newTestPeerIdentity(t, "laptop")
	completed := newReceiveCompletedEvent(t, peer, result, metadata.TransferSucceeded)
	require.False(t, docs.TrustedPeers.Exists())
	require.NoError(t, node.nodeEventManager.EmitEvent(completed))
	finished := nextTransferOutcome(t, appEvents)
	require.Equal(t, metadata.TransferSucceeded, finished.Outcome)
	require.Empty(t, finished.WarningCode)

	reopened, err := openDocumentsIn(dir, documents.KeyStoreFile)
	require.NoError(t, err)
	saved, err := reopened.TrustedPeers.Read()
	require.NoError(t, err)
	fingerprint := peer.Fingerprint()
	require.Len(t, saved.Peers, 1)
	require.Equal(t, hex.EncodeToString(fingerprint[:]), saved.Peers[peer.PeerID()].Fingerprint)
	require.False(t, saved.Peers[peer.PeerID()].TrustedAt.IsZero())

	handler := node.nodeEventHandler()
	secondPeer := newTestPeerIdentity(t, "desktop")
	require.NoError(t, handler(newReceiveCompletedEvent(t, secondPeer, result, metadata.TransferSucceeded)))
	require.Empty(t, nextTransferOutcome(t, appEvents).WarningCode)
	got, err := reopened.TrustedPeers.Read()
	require.NoError(t, err)
	require.Len(t, got.Peers, 2)
	require.Equal(t, saved.Peers[peer.PeerID()], got.Peers[peer.PeerID()])
	secondFingerprint := secondPeer.Fingerprint()
	require.Equal(t, hex.EncodeToString(secondFingerprint[:]), got.Peers[secondPeer.PeerID()].Fingerprint)

	path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, handler(completed))
	require.Empty(t, nextTransferOutcome(t, appEvents).WarningCode)

	changedPeer := newTestPeerIdentity(t, peer.PeerID())
	require.NoError(t, handler(newReceiveCompletedEvent(t, changedPeer, result, metadata.TransferSucceeded)))
	finished = nextTransferOutcome(t, appEvents)
	require.Equal(t, metadata.TransferSucceeded, finished.Outcome)
	require.Equal(t, metadata.TrustSaveFailedWarningCode, finished.WarningCode)

	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestNodeEventSkipsTrustForOtherReceiveOutcomes(t *testing.T) {
	t.Parallel()

	peer := newTestPeerIdentity(t, "laptop")
	accepted := &models.TransferResponse{Accepted: true}
	for _, tc := range []struct {
		name    string
		result  *transfer.ReceiveResult
		outcome metadata.TransferOutcome
	}{
		{"accept once", &transfer.ReceiveResult{Response: accepted, AcceptDecision: transfer.TransferAccept}, metadata.TransferSucceeded},
		{"declined", &transfer.ReceiveResult{Response: &models.TransferResponse{}, AcceptDecision: transfer.TransferDecline}, metadata.TransferDeclined},
		{"failed after acceptance", &transfer.ReceiveResult{Response: accepted, AcceptDecision: transfer.TransferAcceptAndTrust, Err: errors.New("write failed")}, metadata.TransferFailed},
		{"failed before response", &transfer.ReceiveResult{AcceptDecision: transfer.TransferAcceptAndTrust, Err: errors.New("read failed")}, metadata.TransferFailed},
		{"missing response", &transfer.ReceiveResult{AcceptDecision: transfer.TransferAcceptAndTrust, Err: errors.New("missing transfer response")}, metadata.TransferFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			docs, err := openDocumentsIn(t.TempDir(), documents.KeyStoreFile)
			require.NoError(t, err)
			node := &P2PNode{
				logger:               slog.New(slog.DiscardHandler),
				appEventManager:      event.NewManager(context.Background(), nil),
				trustedPeersDocument: docs.TrustedPeers,
			}
			appEvents := collectAppEvents(t, node)
			require.NoError(t, node.nodeEventHandler()(newReceiveCompletedEvent(t, peer, tc.result, tc.outcome)))
			require.Empty(t, nextTransferOutcome(t, appEvents).WarningCode)
			require.False(t, docs.TrustedPeers.Exists())
		})
	}
}

func TestNodeEventTrustErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	docs, err := openDocumentsIn(dir, documents.KeyStoreFile)
	require.NoError(t, err)
	node := &P2PNode{
		logger:               slog.New(slog.DiscardHandler),
		appEventManager:      event.NewManager(context.Background(), nil),
		trustedPeersDocument: docs.TrustedPeers,
	}
	appEvents := collectAppEvents(t, node)
	handler := node.nodeEventHandler()
	result := &transfer.ReceiveResult{
		Response:       &models.TransferResponse{Accepted: true},
		AcceptDecision: transfer.TransferAcceptAndTrust,
	}
	require.NoError(t, handler(newReceiveCompletedEvent(t, nil, result, metadata.TransferSucceeded)))
	require.Equal(t, metadata.TrustSaveFailedWarningCode, nextTransferOutcome(t, appEvents).WarningCode)

	require.ErrorContains(t, handler(newReceiveCompletedEvent(t, nil, &transfer.SendResult{}, metadata.TransferFailed)), "invalid receive completion result")
	require.Empty(t, appEvents)
	require.False(t, docs.TrustedPeers.Exists())

	path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
	const corrupt = "invalid JSON"
	require.NoError(t, os.WriteFile(path, []byte(corrupt), 0600))
	peer := newTestPeerIdentity(t, "laptop")
	require.NoError(t, handler(newReceiveCompletedEvent(t, peer, result, metadata.TransferSucceeded)))
	finished := nextTransferOutcome(t, appEvents)
	require.Equal(t, metadata.TransferSucceeded, finished.Outcome)
	require.Equal(t, metadata.TrustSaveFailedWarningCode, finished.WarningCode)

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, corrupt, string(raw))
}

func TestNodeTransferOutcomes(t *testing.T) {
	t.Parallel()

	const privateCause = "private remote error or filename"
	failure := errors.New(privateCause)
	accepted := &models.TransferResponse{Accepted: true}
	declined := &models.TransferResponse{}

	for _, tc := range []struct {
		name    string
		result  transfer.TransferResult
		outcome metadata.TransferOutcome
		code    metadata.TransferCode
		level   string
	}{
		{"send success", &transfer.SendResult{Accepted: true}, metadata.TransferSucceeded, "transfer_succeeded", "INFO"},
		{"send declined", &transfer.SendResult{}, metadata.TransferDeclined, "transfer_declined", "INFO"},
		{"send error before approval", &transfer.SendResult{Err: failure}, metadata.TransferFailed, "transfer_failed", "WARN"},
		{"send error after approval", &transfer.SendResult{Accepted: true, Err: failure}, metadata.TransferFailed, "transfer_failed", "WARN"},
		{"send timeout", &transfer.SendResult{Err: errors.Join(failure, context.DeadlineExceeded)}, metadata.TransferTimedOut, "transfer_timed_out", "WARN"},
		{"receive success", &transfer.ReceiveResult{Response: accepted}, metadata.TransferSucceeded, "transfer_succeeded", "INFO"},
		{"receive declined", &transfer.ReceiveResult{Response: declined}, metadata.TransferDeclined, "transfer_declined", "INFO"},
		{"receive missing response", &transfer.ReceiveResult{Err: errors.New("missing transfer response")}, metadata.TransferFailed, "transfer_failed", "WARN"},
		{"receive canceled", &transfer.ReceiveResult{Err: errors.Join(failure, context.Canceled)}, metadata.TransferCanceled, "transfer_canceled", "INFO"},
		{"receive canceled by connection close", &transfer.ReceiveResult{Err: &quic.ApplicationError{Remote: true, ErrorCode: metadata.ConnectionCancelCode}}, metadata.TransferCanceled, "transfer_canceled", "INFO"},
		{"receive timeout", &transfer.ReceiveResult{Err: context.DeadlineExceeded}, metadata.TransferTimedOut, "transfer_timed_out", "WARN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var capture diagnosticCapture
			logger := logging.Component(slog.New(slog.NewJSONHandler(&capture, nil)), "node")
			n := &P2PNode{logger: logger, appEventManager: event.NewManager(context.Background(), nil)}
			appEvents := collectAppEvents(t, n)

			direction := metadata.TransferReceive
			internalName := transfer.ReceiveTransferCompletedEvtName
			var internalPayload any = &transfer.ReceiveTransferCompletedPayload{TransferId: "transfer-123", Result: tc.result, Outcome: tc.outcome, Code: tc.code}
			if _, ok := tc.result.(*transfer.SendResult); ok {
				direction = metadata.TransferSend
				internalName = transfer.SendTransferCompletedEvtName
				internalPayload = &transfer.SendTransferCompletedPayload{TransferId: "transfer-123", Result: tc.result, Outcome: tc.outcome, Code: tc.code}
			}

			completed, err := event.NewEvent(internalName, internalPayload)
			require.NoError(t, err)
			require.NoError(t, n.nodeEventHandler()(completed))

			finished := nextTransferOutcome(t, appEvents)
			require.Equal(t, &transfer.TransferFinishedPayload{
				TransferId: "transfer-123",
				Direction:  direction,
				Outcome:    tc.outcome,
				Code:       tc.code,
			}, finished)

			if tc.outcome == metadata.TransferTimedOut {
				advisory := nextAppEvent(t, appEvents)
				require.Equal(t, transfer.TransferTimedOutEvtName, advisory.Name())
				require.Equal(t, finished.TransferId, advisory.Payload().(*transfer.TransferTimedOutPayload).TransferId)
			}

			n.appEventManager.CleanUp()
			require.Empty(t, appEvents)

			output := capture.snapshot()
			require.NotContains(t, output, privateCause)
			decoder := json.NewDecoder(strings.NewReader(output))
			var summary map[string]any
			require.NoError(t, decoder.Decode(&summary))
			assert.Equal(t, tc.level, summary["level"])
			assert.Equal(t, "node", summary["component"])
			assert.Equal(t, "finish_transfer", summary["op"])
			assert.Equal(t, string(tc.code), summary["code"])
			assert.Equal(t, string(tc.outcome), summary["outcome"])
			assert.Equal(t, string(direction), summary["direction"])
			assert.Equal(t, finished.TransferId, summary["transfer_id"])
			require.ErrorIs(t, decoder.Decode(new(any)), io.EOF)
		})
	}
}

func TestNodeReportsTransferOutcomeDeliveryFailure(t *testing.T) {
	t.Parallel()

	n := &P2PNode{logger: slog.New(slog.DiscardHandler), appEventManager: event.NewManager(context.Background(), nil)}
	t.Cleanup(n.appEventManager.CleanUp)
	completed, err := event.NewEvent(transfer.SendTransferCompletedEvtName, &transfer.SendTransferCompletedPayload{
		TransferId: "transfer-123",
		Result:     &transfer.SendResult{Accepted: true},
		Outcome:    metadata.TransferSucceeded,
		Code:       "transfer_succeeded",
	})
	require.NoError(t, err)

	err = n.nodeEventHandler()(completed)
	require.ErrorIs(t, err, event.ErrHandlerNotRegistered)
	require.ErrorContains(t, err, "publish transfer outcome")
}

func TestNodeEventManagerLifecycle(t *testing.T) {
	t.Parallel()

	internalEvent, err := event.NewEvent("node.test", &nodeTestEventPayload{})
	require.NoError(t, err)

	var node *P2PNode
	require.True(t, t.Run("accepts events after start", func(t *testing.T) {
		node = newStartedTestNode(t)
		require.NotNil(t, node.nodeEventManager)
		require.NotSame(t, node.appEventManager, node.nodeEventManager)
		require.Error(t, node.nodeEventManager.RegisterEventHandler(func(event.Event) error {
			return nil
		}), "the constructor must register the node handler")

		emitted := make(chan error, 1)
		go func() {
			emitted <- node.nodeEventManager.EmitEvent(internalEvent)
		}()
		select {
		case err := <-emitted:
			require.NoError(t, err)
		case <-time.After(nodeTestTimeout):
			t.Fatal("node event listener did not start")
		}
	}))

	require.ErrorIs(t, node.nodeEventManager.EmitEvent(internalEvent), event.ErrManagerClosed)
}

func TestRegisterEventHandler(t *testing.T) {
	t.Parallel()

	t.Run("receives emitted event", func(t *testing.T) {
		t.Parallel()

		node := newStartedTestNode(t)

		received := make(chan event.Event, 1)

		err := node.RegisterEventHandler(func(e event.Event) error {
			received <- e
			return nil
		})

		require.NoError(t, err)

		expectedEvent, err := event.NewEvent(
			"node.test",
			&nodeTestEventPayload{
				Message: "hello",
			},
		)
		require.NoError(t, err)

		err = node.appEventManager.EmitEvent(expectedEvent)
		require.NoError(t, err)

		select {
		case got := <-received:
			assert.Equal(t, expectedEvent.Name(), got.Name())

			payload, ok := got.Payload().(*nodeTestEventPayload)
			require.True(t, ok)

			assert.Equal(t, "hello", payload.Message)

		case <-time.After(nodeTestTimeout):
			t.Fatal("timed out waiting for registered event handler")
		}
	})
}
