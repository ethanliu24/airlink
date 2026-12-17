package node

import (
	"airlink/internal/event"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/transfer"
	"airlink/internal/transfer/models"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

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

func newReceiveCompletedEvent(t *testing.T, peer *security.PeerIdentity, result transfer.TransferResult) event.Event {
	t.Helper()
	completed, err := event.NewEvent(transfer.ReceiveTransferCompletedEvtName, &transfer.ReceiveTransferCompletedPayload{
		TransferId: "transfer-123",
		Result:     result,
		Peer:       peer,
	})
	require.NoError(t, err)
	return completed
}

func TestNodeEventSavesTrustedPeer(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	docs, err := openDocumentsIn(dir, "file")
	require.NoError(t, err)
	addr, err := CreateUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)
	node, err := newP2PNode(addr, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
	require.NoError(t, err)
	t.Cleanup(node.Cleanup)
	node.nodeEventManager.StartListening()

	result := &transfer.ReceiveResult{
		Response:       &models.TransferResponse{Accepted: true},
		AcceptDecision: transfer.TransferAcceptAndTrust,
	}
	peer := newTestPeerIdentity(t, "laptop")
	completed := newReceiveCompletedEvent(t, peer, result)
	require.False(t, docs.trustedPeers.Exists())
	require.NoError(t, node.nodeEventManager.EmitEvent(completed))
	require.Eventually(t, docs.trustedPeers.Exists, nodeTestTimeout, time.Millisecond)

	reopened, err := openDocumentsIn(dir, "file")
	require.NoError(t, err)
	saved, err := reopened.trustedPeers.Read()
	require.NoError(t, err)
	fingerprint := peer.Fingerprint()
	require.Len(t, saved.Peers, 1)
	require.Equal(t, hex.EncodeToString(fingerprint[:]), saved.Peers[peer.PeerID()].Fingerprint)
	require.False(t, saved.Peers[peer.PeerID()].TrustedAt.IsZero())

	handler := node.nodeEventHandler()
	secondPeer := newTestPeerIdentity(t, "desktop")
	require.NoError(t, handler(newReceiveCompletedEvent(t, secondPeer, result)))
	got, err := reopened.trustedPeers.Read()
	require.NoError(t, err)
	require.Len(t, got.Peers, 2)
	require.Equal(t, saved.Peers[peer.PeerID()], got.Peers[peer.PeerID()])
	secondFingerprint := secondPeer.Fingerprint()
	require.Equal(t, hex.EncodeToString(secondFingerprint[:]), got.Peers[secondPeer.PeerID()].Fingerprint)

	path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, handler(completed))
	changedPeer := newTestPeerIdentity(t, peer.PeerID())
	require.ErrorContains(t, handler(newReceiveCompletedEvent(t, changedPeer, result)), "fingerprint changed")
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestNodeEventSkipsTrustForOtherReceiveOutcomes(t *testing.T) {
	t.Parallel()

	peer := newTestPeerIdentity(t, "laptop")
	accepted := &models.TransferResponse{Accepted: true}
	for _, tc := range []struct {
		name   string
		result *transfer.ReceiveResult
	}{
		{"accept once", &transfer.ReceiveResult{Response: accepted, AcceptDecision: transfer.TransferAccept}},
		{"declined", &transfer.ReceiveResult{Response: &models.TransferResponse{}, AcceptDecision: transfer.TransferDecline}},
		{"failed after acceptance", &transfer.ReceiveResult{Response: accepted, AcceptDecision: transfer.TransferAcceptAndTrust, Err: errors.New("write failed")}},
		{"failed before response", &transfer.ReceiveResult{AcceptDecision: transfer.TransferAcceptAndTrust, Err: errors.New("read failed")}},
		{"missing response", &transfer.ReceiveResult{AcceptDecision: transfer.TransferAcceptAndTrust}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			docs, err := openDocumentsIn(t.TempDir(), "file")
			require.NoError(t, err)
			node := &P2PNode{trustedPeersDocument: docs.trustedPeers}
			require.NoError(t, node.nodeEventHandler()(newReceiveCompletedEvent(t, peer, tc.result)))
			require.False(t, docs.trustedPeers.Exists())
		})
	}
}

func TestNodeEventTrustErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	docs, err := openDocumentsIn(dir, "file")
	require.NoError(t, err)
	node := &P2PNode{trustedPeersDocument: docs.trustedPeers}
	handler := node.nodeEventHandler()
	result := &transfer.ReceiveResult{
		Response:       &models.TransferResponse{Accepted: true},
		AcceptDecision: transfer.TransferAcceptAndTrust,
	}
	require.ErrorContains(t, handler(newReceiveCompletedEvent(t, nil, result)), "missing peer identity")
	require.ErrorContains(t, handler(newReceiveCompletedEvent(t, nil, &transfer.SendResult{})), "invalid receive completion result")
	require.False(t, docs.trustedPeers.Exists())

	path := filepath.Join(dir, metadata.TrustedPeersDocumentName)
	const corrupt = "invalid JSON"
	require.NoError(t, os.WriteFile(path, []byte(corrupt), 0600))
	peer := newTestPeerIdentity(t, "laptop")
	require.ErrorContains(t, handler(newReceiveCompletedEvent(t, peer, result)), "decode JSON document")
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, corrupt, string(raw))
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
