package node

import (
	"airlink/internal/discovery"
	"airlink/internal/documents"
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockMDNSDiscovery struct {
	start    func() error
	stop     func() error
	discover func(context.Context) ([]discovery.Peer, error)
}

func (d *mockMDNSDiscovery) Start() error {
	return d.start()
}

func (d *mockMDNSDiscovery) Stop() error {
	return d.stop()
}

func (d *mockMDNSDiscovery) Discover(ctx context.Context) ([]discovery.Peer, error) {
	if d.discover == nil {
		return nil, nil
	}

	return d.discover(ctx)
}

func newNoopMDNSDiscovery(
	_ *net.UDPAddr,
	_ metadata.PeerId,
	_ string,
) (discovery.Discovery, error) {
	return &mockMDNSDiscovery{
		start: func() error { return nil },
		stop:  func() error { return nil },
	}, nil
}

func TestP2PNodeVisibilitySetting(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		persistHidden bool
		updateHidden  bool
	}{
		{name: "default visible"},
		{name: "persisted hidden", persistHidden: true},
		{name: "hidden before startup", updateHidden: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			docs := testDocuments(t)
			setHidden := func(settings *documents.SettingsDocument) error {
				settings.VisibleOnNetwork = false
				return nil
			}
			if tc.persistHidden {
				require.NoError(t, docs.Settings.Update(setHidden))
			}

			var starts, stops int
			var polls atomic.Int32
			n, err := newP2PNode(&net.UDPAddr{}, docs, mockListen, mockOpenReader,
				func(*net.UDPAddr, metadata.PeerId, string) (discovery.Discovery, error) {
					return &mockMDNSDiscovery{
						start: func() error { starts++; return nil },
						stop:  func() error { stops++; return nil },
						discover: func(context.Context) ([]discovery.Peer, error) {
							polls.Add(1)
							return nil, nil
						},
					}, nil
				}, nil)
			require.NoError(t, err)
			n.receiver = &mockReceiver{
				listenFunc:  func(*tls.Config, *quic.Config) error { return nil },
				cleanUpFunc: func() {},
			}
			t.Cleanup(n.Cleanup)

			if tc.updateHidden {
				require.NoError(t, docs.Settings.Update(func(settings *documents.SettingsDocument) error {
					settings.VisibleOnNetwork = true
					return nil
				}))
				require.NoError(t, docs.Settings.Update(setHidden))
			}
			require.Zero(t, starts)
			require.Zero(t, stops)
			require.NoError(t, n.Start())
			if tc.persistHidden || tc.updateHidden {
				require.Zero(t, starts)
			} else {
				require.Equal(t, 1, starts)
			}
			require.Zero(t, stops)

			require.NoError(t, docs.Settings.Update(func(settings *documents.SettingsDocument) error {
				settings.VisibleOnNetwork = true
				return nil
			}))
			require.Equal(t, 1, starts)
			require.NoError(t, docs.Settings.Update(func(settings *documents.SettingsDocument) error {
				settings.AutoAcceptTrustedPeers = !settings.AutoAcceptTrustedPeers
				return nil
			}))
			require.NoError(t, n.GoOnline())
			require.Equal(t, 1, starts)

			require.NoError(t, docs.Settings.Update(setHidden))
			require.NoError(t, docs.Settings.Update(setHidden))
			require.Equal(t, 1, stops)
			n.StartPeerDiscovery(time.Millisecond)
			require.Eventually(t, func() bool { return polls.Load() > 0 }, nodeTestTimeout, time.Millisecond)
			n.StopPeerDiscovery()
			require.Equal(t, 1, starts)
			require.Equal(t, 1, stops)
		})
	}
}

func TestNewP2PNodeReturnsMDNSDiscoveryError(t *testing.T) {
	addr, err := CreateUDPAddress(nodeTestIP, 1234)
	require.NoError(t, err)

	wantErr := errors.New("mDNS discovery creation failed")
	node, err := newP2PNode(
		addr,
		testDocuments(t),
		mockListen,
		mockOpenReader,
		func(addr *net.UDPAddr, nodeID metadata.PeerId, _ string) (discovery.Discovery, error) {
			return nil, wantErr
		},
		nil,
	)

	require.ErrorIs(t, err, wantErr)
	assert.Nil(t, node)
}

func TestP2PNodeStartBeginsDiscoveryAfterListening(t *testing.T) {
	addr, err := CreateUDPAddress(nodeTestIP, 1234)
	require.NoError(t, err)

	order := make([]string, 0, 2)

	mdns := &mockMDNSDiscovery{
		start: func() error {
			order = append(order, "discovery")
			return nil
		},
		stop: func() error { return nil },
	}

	node, err := newP2PNode(
		addr,
		testDocuments(t),
		mockListen,
		mockOpenReader,
		func(addr *net.UDPAddr, nodeID metadata.PeerId, _ string) (discovery.Discovery, error) {
			return mdns, nil
		},
		nil,
	)
	node.receiver = &mockReceiver{
		listenFunc: func(tlsCfg *tls.Config, quicCfg *quic.Config) error {
			order = append(order, "listener")
			return nil
		},
		cleanUpFunc: func() {},
	}

	require.NoError(t, err)

	require.NoError(t, node.Start())
	assert.Equal(t, []string{"listener", "discovery"}, order)

	node.Cleanup()
}

func TestP2PNodeStartDoesNotAdvertiseWhenListeningFails(t *testing.T) {
	addr, err := CreateUDPAddress(nodeTestIP, 1234)
	require.NoError(t, err)

	started := false
	node, err := newP2PNode(
		addr,
		testDocuments(t),
		mockListen,
		mockOpenReader,
		func(addr *net.UDPAddr, nodeID metadata.PeerId, _ string) (discovery.Discovery, error) {
			return &mockMDNSDiscovery{
				start: func() error {
					started = true
					return nil
				},
				stop: func() error { return nil },
			}, nil
		},
		nil,
	)
	require.NoError(t, err)

	require.Error(t, node.Start())
	assert.False(t, started)

	node.Cleanup()
}

func TestP2PNodePeerDiscovery(t *testing.T) {
	t.Parallel()

	expected := discovery.Peer{
		Id:   metadata.PeerId("peer-1"),
		Name: "Test",
		Address: &net.UDPAddr{
			IP:   net.ParseIP("192.0.2.20"),
			Port: 1234,
		},
	}

	node, err := newP2PNode(
		&net.UDPAddr{
			IP:   net.ParseIP(nodeTestIP),
			Port: 1234,
		},
		testDocuments(t),
		mockListen,
		mockOpenReader,
		func(addr *net.UDPAddr, nodeID metadata.PeerId, _ string) (discovery.Discovery, error) {
			return &mockMDNSDiscovery{
				start: func() error { return nil },
				stop:  func() error { return nil },
				discover: func(context.Context) ([]discovery.Peer, error) {
					return []discovery.Peer{expected}, nil
				},
			}, nil
		},
		nil,
	)

	require.NoError(t, err)

	node.peerManager.Discover(context.Background())
	records := node.GetPeers()

	require.NoError(t, err)
	require.Len(t, records, 1)

	assert.Equal(t, expected, records[0].Peer)
	assert.False(t, records[0].FirstSeenAt.IsZero())
	assert.Equal(t, records[0].FirstSeenAt, records[0].LastSeenAt)

	t.Cleanup(node.Cleanup)
}

func TestP2PNodeStartPeerDiscovery(t *testing.T) {
	var discoverCalls atomic.Int32

	mdns := &mockMDNSDiscovery{
		discover: func(context.Context) ([]discovery.Peer, error) {
			discoverCalls.Add(1)
			return nil, nil
		},
	}

	peerManager, err := discovery.NewPeerManager(
		metadata.PeerId("local-node"),
		mdns,
	)
	require.NoError(t, err)

	node := &P2PNode{
		peerManager: peerManager,
	}

	// Start with a long interval so no discovery happens yet.
	node.StartPeerDiscovery(time.Hour)

	// Starting again should replace the previous polling loop.
	restarted := make(chan struct{})

	go func() {
		node.StartPeerDiscovery(10 * time.Millisecond)
		close(restarted)
	}()

	select {
	case <-restarted:
	case <-time.After(nodeTestTimeout):
		t.Fatal("restarting peer discovery timed out")
	}

	t.Cleanup(node.StopPeerDiscovery)

	// Verify the new polling loop performs discovery periodically.
	require.Eventually(t, func() bool {
		return discoverCalls.Load() >= 2
	}, nodeTestTimeout, 5*time.Millisecond)
}

func TestP2PNodeStopPeerDiscovery(t *testing.T) {
	var discoverCalls atomic.Int32

	mdns := &mockMDNSDiscovery{
		discover: func(context.Context) ([]discovery.Peer, error) {
			discoverCalls.Add(1)
			return nil, nil
		},
	}

	peerManager, err := discovery.NewPeerManager(
		metadata.PeerId("local-node"),
		mdns,
	)
	require.NoError(t, err)

	node := &P2PNode{
		peerManager: peerManager,
	}

	pollingFrequency := 100 * time.Millisecond

	node.StartPeerDiscovery(pollingFrequency)
	t.Cleanup(node.StopPeerDiscovery)

	// Wait until the first discovery happens.
	require.Eventually(t, func() bool {
		return discoverCalls.Load() >= 1
	}, nodeTestTimeout, 5*time.Millisecond)

	node.StopPeerDiscovery()

	callsAfterStop := discoverCalls.Load()

	// Wait several polling intervals and verify no more discoveries occur.
	time.Sleep(3 * pollingFrequency)

	assert.Equal(t, callsAfterStop, discoverCalls.Load())

	// Stopping again should be safe.
	node.StopPeerDiscovery()
}

func TestPeerDiscoveryLogsFailureStreakAndKeepsPeers(t *testing.T) {
	type answer struct {
		peers []discovery.Peer
		err   error
	}

	queries := make(chan struct{})
	answers := make(chan answer)
	mdns := &mockMDNSDiscovery{discover: func(ctx context.Context) ([]discovery.Peer, error) {
		select {
		case queries <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}

		select {
		case result := <-answers:
			return result.peers, result.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	manager, err := discovery.NewPeerManager("local", mdns)
	require.NoError(t, err)

	var capture diagnosticCapture
	logger := slog.New(slog.NewJSONHandler(&capture, nil))
	n := &P2PNode{peerManager: manager, discoveryLogger: logging.Component(logger, "discovery")}
	n.StartPeerDiscovery(time.Millisecond)
	t.Cleanup(n.StopPeerDiscovery)

	waitForQuery := func() {
		t.Helper()

		select {
		case <-queries:
		case <-time.After(nodeTestTimeout):
			t.Fatal("discovery did not continue polling")
		}
	}

	waitForQuery()
	answers <- answer{peers: []discovery.Peer{{Id: "known-peer"}}}
	waitForQuery()
	require.Len(t, n.GetPeers(), 1)

	failure := errors.New("private network address")
	for range 2 {
		answers <- answer{err: failure}
		waitForQuery()
		require.Len(t, n.GetPeers(), 1)
	}

	answers <- answer{}
	waitForQuery()
	n.StopPeerDiscovery()
	require.Empty(t, n.GetPeers())

	output := capture.snapshot()
	require.NotContains(t, output, "private network address")
	decoder := json.NewDecoder(strings.NewReader(output))
	var failed, recovered map[string]any
	require.NoError(t, decoder.Decode(&failed))
	require.Equal(t, "WARN", failed["level"])
	require.Equal(t, "discovery", failed["component"])
	require.Equal(t, "discovery_poll_failed", failed["code"])
	require.NoError(t, decoder.Decode(&recovered))
	require.Equal(t, "INFO", recovered["level"])
	require.Equal(t, "Peer discovery recovered", recovered["msg"])
	require.False(t, decoder.More())
}
