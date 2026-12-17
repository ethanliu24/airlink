package node

import (
	"airlink/internal/discovery"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	nodeTestIP      = "127.0.0.1"
	nodeTestTimeout = 2 * time.Second
)

func mockOpenReader(path string) (file.Reader, error) {
	return nil, nil
}

const (
	TEST_VALID_IP   = "127.0.0.1"
	TEST_IPV6       = "2001:db8::1"
	TEST_INVALID_IP = "999.999.999.999"
)

func TestCreateUDPAddress(t *testing.T) {
	t.Parallel()

	t.Run("success with ipv4", func(t *testing.T) {
		port := 8080
		addr, err := CreateUDPAddress(TEST_VALID_IP, port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Equal(t, TEST_VALID_IP, addr.IP.String())
		assert.Equal(t, port, addr.Port)
	})

	t.Run("success with ipv6", func(t *testing.T) {
		port := 9000
		addr, err := CreateUDPAddress(TEST_IPV6, port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Equal(t, TEST_IPV6, addr.IP.String())
		assert.Equal(t, port, addr.Port)
	})

	t.Run("success with port zero for dynamic allocation", func(t *testing.T) {
		port := 0
		addr, err := CreateUDPAddress(TEST_VALID_IP, port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Equal(t, TEST_VALID_IP, addr.IP.String())
		assert.Equal(t, port, addr.Port) // The address structure will hold 0 until bound
	})

	t.Run("success with empty ip defaults to wildcard listener", func(t *testing.T) {
		port := 53
		addr, err := CreateUDPAddress("", port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Nil(t, addr.IP) // Go resolves an empty string host to a nil IP field
		assert.Equal(t, port, addr.Port)
	})

	t.Run("error with invalid ip format", func(t *testing.T) {
		addr, err := CreateUDPAddress(TEST_INVALID_IP, 1234)

		assert.Error(t, err)
		assert.Nil(t, addr)
	})

	t.Run("error with negative port range", func(t *testing.T) {
		addr, err := CreateUDPAddress(TEST_VALID_IP, -1)

		assert.Error(t, err)
		assert.Nil(t, addr)
	})

	t.Run("error with port range overflow", func(t *testing.T) {
		addr, err := CreateUDPAddress(TEST_VALID_IP, 65536)

		assert.Error(t, err)
		assert.Nil(t, addr)
	})
}

func newStartedTestNode(t *testing.T) *P2PNode {
	t.Helper()

	addr, err := CreateUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)

	node, err := newP2PNode(addr, testDocuments(t), mockListen, mockOpenReader, newNoopMDNSDiscovery)
	require.NoError(t, err)

	node.receiver = &mockReceiver{
		listenFunc:  func(tlsCfg *tls.Config, quicCfg *quic.Config) error { return nil },
		cleanUpFunc: func() {},
	}

	err = node.Start()
	require.NoError(t, err)

	t.Cleanup(node.Cleanup)

	return node
}

func TestNewP2PNodeInternal(t *testing.T) {
	discardHandler := slog.NewTextHandler(io.Discard, nil)
	logger := slog.New(discardHandler)
	slog.SetDefault(logger)

	t.Parallel()

	t.Run("success", func(t *testing.T) {
		addr, err := CreateUDPAddress(nodeTestIP, 1234)
		require.NoError(t, err)

		docs, err := openDocumentsIn(t.TempDir(), "file")
		require.NoError(t, err)
		node, err := newP2PNode(addr, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery)
		require.NoError(t, err)
		t.Cleanup(node.Cleanup)

		assert.Equal(t, fmt.Sprintf("%s:1234", nodeTestIP), node.addr.String())
		require.NotNil(t, node.trustedPeersDocument)
		require.Same(t, docs.trustedPeers, node.trustedPeersDocument)
		require.False(t, node.trustedPeersDocument.Exists())
	})
}

func TestNewP2PNodeStoresAndAdvertisesIdentity(t *testing.T) {
	addr, err := CreateUDPAddress(nodeTestIP, 1234)
	require.NoError(t, err)

	var receivedID metadata.PeerId
	var receivedName string

	p2pNode, err := newP2PNode(
		addr,
		testDocuments(t),
		mockListen,
		mockOpenReader,
		func(_ *net.UDPAddr, nodeID metadata.PeerId, name string) (discovery.Discovery, error) {
			receivedID = nodeID
			receivedName = name

			return &mockMDNSDiscovery{
				start: func() error { return nil },
				stop:  func() error { return nil },
			}, nil
		},
	)

	require.NoError(t, err)
	t.Cleanup(p2pNode.Cleanup)

	assert.NotEmpty(t, p2pNode.NodeID())
	assert.Equal(t, p2pNode.NodeID(), receivedID)
	profile, err := p2pNode.profileDocument.Read()
	require.NoError(t, err)
	require.Equal(t, receivedID, profile.NodeId)
	id, err := uuid.Parse(profile.NodeId)
	require.NoError(t, err)
	require.Equal(t, uuid.Version(7), id.Version())
	require.False(t, profile.CreatedAt.IsZero())
	wantName, err := defaultDisplayName()
	require.NoError(t, err)
	require.NotEmpty(t, wantName)
	require.Equal(t, wantName, profile.DisplayName)
	require.Equal(t, profile.DisplayName, receivedName)
}

func TestNewP2PNodeRestoresIdentity(t *testing.T) {
	addr1, err := CreateUDPAddress(nodeTestIP, 1111)
	require.NoError(t, err)

	addr2, err := CreateUDPAddress(nodeTestIP, 2222)
	require.NoError(t, err)

	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	node1, err := newP2PNode(addr1, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery)
	require.NoError(t, err)
	node1.Cleanup()
	docs = testDocumentsIn(t, dir)

	node2, err := newP2PNode(addr2, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery)
	require.NoError(t, err)
	t.Cleanup(node2.Cleanup)

	assert.Equal(t, node1.NodeID(), node2.NodeID())
	assert.Equal(t, node1.identity.Fingerprint(), node2.identity.Fingerprint())
	saved, err := docs.profile.Read()
	require.NoError(t, err)
	require.Equal(t, node2.NodeID(), saved.NodeId)
}

func TestIdentityRejectsCorruptStorageBeforeListening(t *testing.T) {
	for _, tc := range []struct {
		name, file, contents, want string
	}{
		{"broken JSON", metadata.IdentityDocumentName, "{", "read node profile"},
		{"unknown version", metadata.IdentityDocumentName, `{"version":99,"data":{}}`, "read node profile"},
		{"broken PEM", metadata.PrivateKeyDocumentName, "broken", "load private key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, tc.file)
			require.NoError(t, os.WriteFile(path, []byte(tc.contents), 0600))
			listen := func(string, *net.UDPAddr) (*net.UDPConn, error) {
				t.Fatal("started listening with invalid storage")
				return nil, nil
			}
			n, err := newP2PNode(&net.UDPAddr{}, testDocumentsIn(t, dir), listen, mockOpenReader, newNoopMDNSDiscovery)
			require.ErrorContains(t, err, tc.want)
			require.Nil(t, n)
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.True(t, string(got) == tc.contents)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
		})
	}
}
