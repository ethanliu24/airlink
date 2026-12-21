package node

import (
	"airlink/internal/discovery"
	"airlink/internal/documents"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestP2PNodeStart(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		node := newStartedTestNode(t)

		require.NotNil(t, node.receiver)

		err := node.Start()

		assert.Error(t, err, "starting an already-running node should fail")
	})

	t.Run("starts event listener", func(t *testing.T) {
		t.Parallel()

		node := newStartedTestNode(t)

		require.NotNil(t, node.appEventManager)
	})
}

func TestNodeLifecycleReleasesSocketForNewNode(t *testing.T) {
	t.Parallel()

	profileDir := t.TempDir()
	addr := &net.UDPAddr{IP: net.ParseIP(nodeTestIP)}
	var id NodeId

	for range 3 {
		docs, err := openDocumentsIn(profileDir, documents.KeyStoreFile)
		require.NoError(t, err)
		n, err := newP2PNode(addr, docs, net.ListenUDP, file.OpenReader, newNoopMDNSDiscovery, nil)
		if errors.Is(err, os.ErrPermission) {
			t.Skipf("loopback UDP unavailable: %v", err)
		}
		require.NoError(t, err)
		t.Cleanup(n.Cleanup)

		if id == "" {
			id = n.NodeID()
		}
		require.Equal(t, id, n.NodeID())
		addr = n.addr.(*net.UDPAddr)

		_, err = n.SendFile(id, addr, "unused.txt")
		require.ErrorIs(t, err, ErrNodeNotStarted)
		require.NoError(t, n.Start())
		n.Cleanup()
		n.Cleanup()
		require.ErrorIs(t, n.Start(), ErrNodeClosed)
		_, err = n.SendFile(id, addr, "unused.txt")
		require.ErrorIs(t, err, ErrNodeClosed)
	}

	// The last node also releases the address before Cleanup returns.
	socket, err := net.ListenUDP("udp", addr)
	require.NoError(t, err)
	require.NoError(t, socket.Close())
}

func TestP2PNodeCleanupLogsFailureAfterCleanup(t *testing.T) {
	t.Parallel()

	var capture diagnosticCapture
	logger := slog.New(slog.NewJSONHandler(&capture, nil))

	discover := func(*net.UDPAddr, metadata.PeerId, string) (discovery.Discovery, error) {
		return &mockMDNSDiscovery{
			start: func() error { return nil },
			stop:  func() error { return fmt.Errorf("private interface name: %w", os.ErrPermission) },
		}, nil
	}

	n, err := newP2PNode(&net.UDPAddr{}, testDocuments(t), mockListen, mockOpenReader, discover, logger)
	require.NoError(t, err)

	receiverCleanedUp := false
	n.receiver = &mockReceiver{
		cleanUpFunc: func() {
			receiverCleanedUp = true
			assert.Empty(t, capture.snapshot())
		},
	}

	require.NoError(t, n.GoOnline())
	n.Cleanup()
	assert.True(t, receiverCleanedUp)

	output := capture.snapshot()
	assert.NotContains(t, output, "private interface name")

	var record map[string]any
	require.NoError(t, json.Unmarshal([]byte(output), &record))
	assert.Equal(t, "WARN", record["level"])
	assert.Equal(t, "node", record["component"])
	assert.Equal(t, "cleanup", record["op"])
	assert.Equal(t, "discovery_stop_failed", record["code"])
	assert.Equal(t, "permission", record["cause_type"])
}
