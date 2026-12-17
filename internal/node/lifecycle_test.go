package node

import (
	"airlink/internal/discovery"
	"airlink/internal/metadata"
	"encoding/json"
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
