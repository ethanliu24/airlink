package node

import (
	"airlink/internal/discovery"
	"airlink/internal/metadata"
	"airlink/internal/storage"
	"net"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testDocuments(t *testing.T) *documents {
	t.Helper()
	identity, err := storage.OpenDocumentIn(t.TempDir(), metadata.IdentityDocumentName,
		&storage.JSONCodec[IdentityDocument]{Version: metadata.IdentityDocumentVersion}, nil)
	require.NoError(t, err)
	return &documents{identity: identity}
}

func TestDisplayNameFromHostname(t *testing.T) {
	for _, tt := range []struct {
		hostname string
		want     string
	}{
		{"laptop", "laptop"},
		{"laptop.", "laptop"},
		{"laptop.local", "laptop"},
		{"laptop.local.", "laptop"},
		{"laptop.local.example.", "laptop.local.example"},
	} {
		t.Run(tt.hostname, func(t *testing.T) {
			got, err := displayNameFromHostname(tt.hostname)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDisplayNameFromHostnameRejectsEmptyName(t *testing.T) {
	for _, hostname := range []string{"", "  ", ".", ".local", ".local."} {
		name, err := displayNameFromHostname(hostname)
		require.Error(t, err, "hostname %q", hostname)
		require.Empty(t, name)
	}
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
	profile, err := p2pNode.identityDocument.Read()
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

func TestNewP2PNodesHaveDifferentIDs(t *testing.T) {
	addr1, err := CreateUDPAddress(nodeTestIP, 1111)
	require.NoError(t, err)

	addr2, err := CreateUDPAddress(nodeTestIP, 2222)
	require.NoError(t, err)

	docs := testDocuments(t)
	node1, err := newP2PNode(addr1, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery)
	require.NoError(t, err)
	t.Cleanup(node1.Cleanup)

	node2, err := newP2PNode(addr2, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery)
	require.NoError(t, err)
	t.Cleanup(node2.Cleanup)

	assert.NotEqual(t, node1.NodeID(), node2.NodeID())
	saved, err := docs.identity.Read()
	require.NoError(t, err)
	require.Equal(t, node2.NodeID(), saved.NodeId)
}
