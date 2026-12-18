package node

import (
	"airlink/internal/discovery"
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newRuntimeTestNode(t *testing.T, capture *diagnosticCapture, discover discovery.DiscoverMDNSFunc) *P2PNode {
	t.Helper()

	addr, err := CreateUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)
	docs, err := documents.OpenDocumentsIn(t.TempDir(), "file")
	require.NoError(t, err)

	logger := slog.New(slog.NewJSONHandler(capture, nil))
	n, err := newP2PNode(addr, docs, net.ListenUDP, file.OpenReader, discover, logger)
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("loopback UDP unavailable: %v", err)
	}
	require.NoError(t, err)
	t.Cleanup(n.Cleanup)

	return n
}

func TestUnexpectedListenerLossPublishesUnavailable(t *testing.T) {
	t.Parallel()

	var capture diagnosticCapture
	n := newRuntimeTestNode(t, &capture, newNoopMDNSDiscovery)
	events := collectAppEvents(t, n)
	require.NoError(t, n.Start())

	require.NoError(t, n.transport.Conn.Close())
	e := nextAppEvent(t, events)
	require.Equal(t, ReceivingUnavailableEvtName, e.Name())
	require.Equal(t, &ReceivingUnavailablePayload{Code: "listener_accept_failed"}, e.Payload())

	n.lifecycleMu.Lock()
	listening := n.listening
	n.lifecycleMu.Unlock()
	require.False(t, listening)

	n.Cleanup()
	require.Empty(t, events)
	output := capture.snapshot()
	require.Equal(t, 1, strings.Count(output, "\"code\":\"listener_accept_failed\""))
	require.NotContains(t, output, n.addr.String())
	require.NotContains(t, output, "\"level\":\"WARN\"")
}

func TestPeerTrustWarningsAreDeduplicatedAndBounded(t *testing.T) {
	t.Parallel()

	var capture diagnosticCapture
	n := newRuntimeTestNode(t, &capture, newNoopMDNSDiscovery)
	events := collectAppEvents(t, n)
	const first, second = "first-trusted-peer", "second-trusted-peer"
	for range 5 {
		n.peerTrustChanged(first)
	}
	n.peerTrustChanged(second)

	for _, id := range []NodeId{first, second} {
		e := nextAppEvent(t, events)
		require.Equal(t, PeerTrustWarningEvtName, e.Name())
		require.Equal(t, &PeerTrustWarningPayload{PeerId: id, Code: "peer_fingerprint_changed"}, e.Payload())
	}
	require.Empty(t, events)

	output := capture.snapshot()
	require.Equal(t, 2, strings.Count(output, "\"code\":\"peer_fingerprint_changed\""))
	require.NotContains(t, output, first)
	require.NotContains(t, output, second)

	now := time.Now().Add(2 * trustWarningInterval)
	for i := range maxTrustWarnings + 1 {
		require.True(t, n.allowTrustWarning(fmt.Sprintf("peer-%d", i), now.Add(time.Duration(i)*time.Millisecond)))
	}
	require.Len(t, n.trustWarnings, maxTrustWarnings)
	require.NotContains(t, n.trustWarnings, "peer-0")
	require.Contains(t, n.trustWarnings, fmt.Sprintf("peer-%d", maxTrustWarnings))
	require.True(t, n.allowTrustWarning(first, now))
}

func TestStartFailureRollsBackSocketAndEvents(t *testing.T) {
	t.Parallel()

	var capture diagnosticCapture
	failure := errors.New("discovery unavailable")
	n := newRuntimeTestNode(t, &capture, func(*net.UDPAddr, metadata.PeerId, string) (discovery.Discovery, error) {
		return &mockMDNSDiscovery{start: func() error { return failure }}, nil
	})
	events := collectAppEvents(t, n)

	require.ErrorIs(t, n.Start(), failure)
	require.ErrorIs(t, n.Start(), ErrNodeClosed)
	require.ErrorIs(t, n.GoOnline(), ErrNodeClosed)
	require.Empty(t, events)
	require.Empty(t, capture.snapshot())

	socket, err := net.ListenUDP("udp", n.addr.(*net.UDPAddr))
	require.NoError(t, err)
	require.NoError(t, socket.Close())

	e, err := event.NewEvent("node.test", &nodeTestEventPayload{})
	require.NoError(t, err)
	require.ErrorIs(t, n.nodeEventManager.EmitEvent(e), event.ErrManagerClosed)
	require.ErrorIs(t, n.appEventManager.EmitEvent(e), event.ErrManagerClosed)
}

func TestShutdownWaitsForDiscoveryAndPendingReceive(t *testing.T) {
	t.Parallel()

	polling := make(chan struct{})
	pollDone := make(chan struct{})
	discoveryStopped := make(chan struct{})
	discover := func(*net.UDPAddr, metadata.PeerId, string) (discovery.Discovery, error) {
		return &mockMDNSDiscovery{
			start: func() error { return nil },
			stop: func() error {
				close(discoveryStopped)
				return nil
			},
			discover: func(ctx context.Context) ([]discovery.Peer, error) {
				close(polling)
				<-ctx.Done()
				close(pollDone)
				return nil, ctx.Err()
			},
		}, nil
	}

	var capture diagnosticCapture
	receiver := newRuntimeTestNode(t, &capture, discover)
	events := collectAppEvents(t, receiver)
	require.NoError(t, receiver.Start())
	receiver.StartPeerDiscovery(time.Millisecond)

	sender := newLoopbackTestNode(t, func(event.Event) error { return nil })
	source := filepath.Join(t.TempDir(), "source.txt")
	require.NoError(t, os.WriteFile(source, []byte("test file"), 0600))
	_, err := sender.SendFile(receiver.NodeID(), receiver.addr.(*net.UDPAddr), source)
	require.NoError(t, err)

	e := nextAppEvent(t, events)
	require.Equal(t, transfer.RequestTransferAcceptanceEvtName, e.Name())
	prompt := e.Payload().(*transfer.RequestTransferAcceptancePayload)
	select {
	case <-polling:
	case <-time.After(nodeTestTimeout):
		t.Fatal("discovery poll did not start")
	}

	offlining := make(chan struct{})
	offline := make(chan error, 1)
	go func() {
		close(offlining)
		offline <- receiver.GoOffline()
	}()
	<-offlining

	stopped := make(chan struct{}, 2)
	for range 2 {
		go func() {
			receiver.Cleanup()
			stopped <- struct{}{}
		}()
	}

	for range 2 {
		select {
		case <-stopped:
		case <-time.After(nodeTestTimeout):
			t.Fatal("shutdown did not complete with an unanswered prompt")
		}
	}
	select {
	case err := <-offline:
		if err != nil {
			require.ErrorIs(t, err, ErrNodeClosed)
		}
	case <-time.After(nodeTestTimeout):
		t.Fatal("discovery stop remained blocked after shutdown")
	}

	for _, done := range []<-chan struct{}{pollDone, discoveryStopped, prompt.Done} {
		select {
		case <-done:
		default:
			t.Fatal("a producer was still running after shutdown")
		}
	}
	require.Empty(t, events)
	output := capture.snapshot()
	require.NotContains(t, output, "\"level\":\"WARN\"")
	require.NotContains(t, output, "\"level\":\"ERROR\"")
	_, err = receiver.SendFile(sender.NodeID(), sender.addr.(*net.UDPAddr), source)
	require.ErrorIs(t, err, ErrNodeClosed)
}
