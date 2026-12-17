package node

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer"
	"airlink/internal/transport"
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/require"
)

type mockReceiver struct {
	listenFunc  func(tlsCfg *tls.Config, quicCfg *quic.Config) error
	cleanUpFunc func()
}

func (m *mockReceiver) Listen(tlsCfg *tls.Config, quicCfg *quic.Config) error {
	return m.listenFunc(tlsCfg, quicCfg)
}

func (m *mockReceiver) CleanUp() {
	m.cleanUpFunc()
}

type mockListener struct {
	acceptFunc func(context.Context) (transport.Conn, error)
	closeFunc  func() error
}

func (l *mockListener) Accept(ctx context.Context) (transport.Conn, error) {
	return l.acceptFunc(ctx)
}

func (l *mockListener) Close() error {
	return l.closeFunc()
}

func mockListen(network string, address *net.UDPAddr) (*net.UDPConn, error) {
	return &net.UDPConn{}, nil
}

func TestTrustedPeerReceiveApproval(t *testing.T) {
	t.Parallel()

	newNode := func(handler event.EventHandlerFunc) *P2PNode {
		docs, err := openDocumentsIn(t.TempDir(), "file")
		require.NoError(t, err)
		addr, err := CreateUDPAddress(nodeTestIP, 0)
		require.NoError(t, err)
		node, err := newP2PNode(addr, docs, net.ListenUDP, file.OpenReader, newNoopMDNSDiscovery, nil)
		if errors.Is(err, os.ErrPermission) {
			t.Skipf("loopback UDP unavailable: %v", err)
		}
		require.NoError(t, err)
		t.Cleanup(node.Cleanup)
		require.NoError(t, node.RegisterEventHandler(handler))
		require.NoError(t, node.Start())
		return node
	}
	receiveEvents := make(chan event.Event, 4)
	receiver := newNode(func(e event.Event) error {
		receiveEvents <- e
		return nil
	})
	sender := newNode(func(event.Event) error { return nil })
	pin := func(local, remote *P2PNode) {
		fingerprint := remote.identity.Fingerprint()
		require.NoError(t, local.trustedPeersDocument.Write(&TrustedPeersDocument{
			Peers: map[metadata.PeerId]TrustedPeer{
				remote.nodeId: {Fingerprint: hex.EncodeToString(fingerprint[:])},
			},
		}))
	}
	pin(sender, receiver)

	filePath := filepath.Join(t.TempDir(), "file.txt")
	require.NoError(t, os.WriteFile(filePath, []byte("hello"), 0600))
	require.NoError(t, sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath))

	select {
	case got := <-receiveEvents:
		require.Equal(t, transfer.RequestTransferAcceptanceEvtName, got.Name())
		payload, ok := got.Payload().(*transfer.RequestTransferAcceptancePayload)
		require.True(t, ok)
		require.NoError(t, receiver.SubmitTransferAcceptDecision(payload.TransferId, transfer.TransferDecline))
	case <-time.After(nodeTestTimeout):
		t.Fatal("unknown peer did not trigger a manual acceptance prompt")
	}

	pin(receiver, sender)
	require.NoError(t, sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath))
	destination := filepath.Join(t.TempDir(), "received.txt")
	select {
	case got := <-receiveEvents:
		require.Equal(t, transfer.RequestDownloadDestinationEvtName, got.Name())
		payload, ok := got.Payload().(*transfer.RequestDownloadDestinationPayload)
		require.True(t, ok)
		require.NoError(t, receiver.SubmitDownloadDestination(payload.TransferId, destination))
	case <-time.After(nodeTestTimeout):
		t.Fatal("auto-accepted transfer did not request a destination")
	}
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(destination)
		return err == nil && string(data) == "hello"
	}, nodeTestTimeout, time.Millisecond)

	removed, err := receiver.ForgetPeer(sender.nodeId)
	require.NoError(t, err)
	require.True(t, removed)
	require.NoError(t, sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath))
	select {
	case got := <-receiveEvents:
		require.Equal(t, transfer.RequestTransferAcceptanceEvtName, got.Name())
		payload, ok := got.Payload().(*transfer.RequestTransferAcceptancePayload)
		require.True(t, ok)
		require.NoError(t, receiver.SubmitTransferAcceptDecision(payload.TransferId, transfer.TransferDecline))
	case <-time.After(nodeTestTimeout):
		t.Fatal("forgotten peer did not trigger a fresh approval prompt")
	}

	require.NoError(t, sender.trustedPeersDocument.Write(&TrustedPeersDocument{
		Peers: map[metadata.PeerId]TrustedPeer{
			receiver.nodeId: {Fingerprint: hex.EncodeToString(make([]byte, 32))},
		},
	}))
	require.ErrorContains(t, sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath), "fingerprint changed")
}
