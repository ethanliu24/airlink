package node

import (
	"airlink/internal/discovery"
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer"
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
		addr, err := createUDPAddress(TEST_VALID_IP, port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Equal(t, TEST_VALID_IP, addr.IP.String())
		assert.Equal(t, port, addr.Port)
	})

	t.Run("success with ipv6", func(t *testing.T) {
		port := 9000
		addr, err := createUDPAddress(TEST_IPV6, port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Equal(t, TEST_IPV6, addr.IP.String())
		assert.Equal(t, port, addr.Port)
	})

	t.Run("success with port zero for dynamic allocation", func(t *testing.T) {
		port := 0
		addr, err := createUDPAddress(TEST_VALID_IP, port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Equal(t, TEST_VALID_IP, addr.IP.String())
		assert.Equal(t, port, addr.Port) // The address structure will hold 0 until bound
	})

	t.Run("success with empty ip defaults to wildcard listener", func(t *testing.T) {
		port := 53
		addr, err := createUDPAddress("", port)

		require.NoError(t, err)
		require.NotNil(t, addr)
		assert.Nil(t, addr.IP) // Go resolves an empty string host to a nil IP field
		assert.Equal(t, port, addr.Port)
	})

	t.Run("error with invalid ip format", func(t *testing.T) {
		addr, err := createUDPAddress(TEST_INVALID_IP, 1234)

		assert.Error(t, err)
		assert.Nil(t, addr)
	})

	t.Run("error with negative port range", func(t *testing.T) {
		addr, err := createUDPAddress(TEST_VALID_IP, -1)

		assert.Error(t, err)
		assert.Nil(t, addr)
	})

	t.Run("error with port range overflow", func(t *testing.T) {
		addr, err := createUDPAddress(TEST_VALID_IP, 65536)

		assert.Error(t, err)
		assert.Nil(t, addr)
	})
}

func newStartedTestNode(t *testing.T) *P2PNode {
	t.Helper()

	addr, err := createUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)

	node, err := newP2PNode(addr, testDocuments(t), mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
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
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		addr, err := createUDPAddress(nodeTestIP, 1234)
		require.NoError(t, err)

		docs, err := openDocumentsIn(t.TempDir(), documents.KeyStoreFile)
		require.NoError(t, err)
		node, err := newP2PNode(addr, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
		require.NoError(t, err)
		t.Cleanup(node.Cleanup)

		assert.Equal(t, fmt.Sprintf("%s:1234", nodeTestIP), node.addr.String())
		require.NotNil(t, node.trustedPeersDocument)
		require.Same(t, docs.TrustedPeers, node.trustedPeersDocument)
		require.False(t, node.trustedPeersDocument.Exists())
		require.NotNil(t, node.settingsDocument)
		require.Same(t, docs.Settings, node.settingsDocument)
		require.False(t, node.settingsDocument.Exists())
	})
}

func TestNewP2PNodeValidatesSettings(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	node, err := newP2PNode(&net.UDPAddr{}, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
	require.NoError(t, err)
	t.Cleanup(node.Cleanup)

	valid := &documents.SettingsDocument{
		DefaultDownloadLocation:   filepath.Join(dir, "downloads"),
		DownloadToDefaultLocation: true,
		DuplicateFileAction:       file.WriteCommitRaise,
	}
	invalid := *valid
	invalid.DuplicateFileAction = "unknown"
	require.ErrorContains(t, docs.Settings.Create(&invalid), "duplicate file action")
	require.False(t, docs.Settings.Exists())
	require.NoError(t, docs.Settings.Create(valid))

	require.ErrorContains(t, docs.Settings.Write(&invalid), "duplicate file action")
	require.ErrorContains(t, node.UpdateSettings(func(settings *documents.SettingsDocument) error {
		settings.DefaultDownloadLocation = "relative"
		return nil
	}), "default download path must be absolute")
	stored, err := node.GetSettings()
	require.NoError(t, err)
	require.Equal(t, valid, stored)

	// Simulate invalid persisted settings written outside the node.
	reopened := testDocumentsIn(t, dir)
	require.NoError(t, reopened.Settings.Write(&invalid))
	stored, err = node.GetSettings()
	require.ErrorContains(t, err, "duplicate file action")
	require.Nil(t, stored)
}

type diagnosticCapture struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (c *diagnosticCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.Write(p)
}

func (c *diagnosticCapture) snapshot() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.buf.String()
}

func TestNodeDiagnosticIsolation(t *testing.T) {
	addr, err := createUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)

	const privatePath = "/profiles/private-filename"
	const privateCause = "peer-message-with-fingerprint"
	newNode := func(capture *diagnosticCapture, cause error) *P2PNode {
		t.Helper()

		logger := slog.New(slog.NewJSONHandler(capture, &slog.HandlerOptions{Level: slog.LevelDebug}))
		docs, err := openDocumentsIn(t.TempDir(), documents.KeyStoreFile)
		require.NoError(t, err)
		n, err := newP2PNode(addr, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, logger)
		require.NoError(t, err)
		t.Cleanup(n.Cleanup)

		n.receiver = &mockReceiver{
			listenFunc:  func(*tls.Config, *quic.Config) error { return nil },
			cleanUpFunc: func() {},
		}

		require.NoError(t, n.RegisterEventHandler(func(event.Event) error {
			return fmt.Errorf("open destination: %w", &os.PathError{Op: "open", Path: privatePath, Err: cause})
		}))
		require.NoError(t, n.Start())

		return n
	}

	var first, second diagnosticCapture
	a := newNode(&first, fmt.Errorf("%s: %w", privateCause, os.ErrNotExist))
	b := newNode(&second, errors.New(privateCause))

	request, err := event.NewEvent(transfer.RequestDownloadDestinationEvtName, &transfer.RequestDownloadDestinationPayload{})
	require.NoError(t, err)
	require.NoError(t, a.appEventManager.EmitEvent(request))
	require.NoError(t, b.appEventManager.EmitEvent(request))

	readRecords := func(capture *diagnosticCapture, causeType string) float64 {
		t.Helper()
		require.Eventually(t, func() bool {
			return strings.Contains(capture.snapshot(), "event_handler_failed")
		}, nodeTestTimeout, 5*time.Millisecond)

		output := capture.snapshot()
		for _, sensitive := range []string{privatePath, privateCause, a.NodeID(), b.NodeID()} {
			assert.NotContains(t, output, sensitive)
		}
		decoder := json.NewDecoder(strings.NewReader(output))
		var nodeLabel float64
		var handlerFailures int
		for {
			var record map[string]any
			err := decoder.Decode(&record)
			if err == io.EOF {
				break
			}
			require.NoError(t, err)
			label, ok := record["node"].(float64)
			require.True(t, ok)
			if nodeLabel == 0 {
				nodeLabel = label
				assert.Equal(t, "INFO", record["level"])
				assert.Equal(t, "node", record["component"])
				assert.Equal(t, "start", record["op"])
			}
			assert.Equal(t, nodeLabel, label)
			if record["component"] == "event" {
				handlerFailures++
				assert.Equal(t, "ERROR", record["level"])
				assert.Equal(t, "dispatch", record["op"])
				assert.Equal(t, "app", record["manager_role"])
				assert.Equal(t, transfer.RequestDownloadDestinationEvtName, record["event"])
				assert.Equal(t, "event_handler_failed", record["code"])
				assert.Equal(t, causeType, record["cause_type"])
				assert.NotContains(t, record, "transfer_id")
			}
		}
		assert.Equal(t, 1, handlerFailures)
		return nodeLabel
	}

	assert.NotEqual(t, readRecords(&first, "not_found"), readRecords(&second, "filesystem"))
}

type failingDiagnosticWriter struct{ writes int }

func (w *failingDiagnosticWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, errors.New("write failed")
}

func TestNodeStartsWithFailingDiagnosticWriter(t *testing.T) {
	writer := &failingDiagnosticWriter{}
	logger := slog.New(slog.NewJSONHandler(writer, nil))
	n, err := newP2PNode(&net.UDPAddr{}, testDocuments(t), mockListen, mockOpenReader, newNoopMDNSDiscovery, logger)
	require.NoError(t, err)
	t.Cleanup(n.Cleanup)
	n.receiver = &mockReceiver{
		listenFunc:  func(*tls.Config, *quic.Config) error { return nil },
		cleanUpFunc: func() {},
	}
	require.NoError(t, n.Start())
	assert.Equal(t, 1, writer.writes)
}

func TestNewP2PNodeReturnsUDPBindErrorWithoutLogging(t *testing.T) {
	var capture diagnosticCapture
	logger := slog.New(slog.NewJSONHandler(&capture, nil))
	cause := errors.New("bind failure with private data")
	listen := func(string, *net.UDPAddr) (*net.UDPConn, error) {
		return nil, &net.OpError{Op: "listen", Net: "udp", Err: cause}
	}
	n, err := newP2PNode(&net.UDPAddr{}, testDocuments(t), listen, mockOpenReader, newNoopMDNSDiscovery, logger)
	require.Nil(t, n)
	require.ErrorContains(t, err, "bind UDP socket")
	require.ErrorIs(t, err, cause)
	assert.Empty(t, capture.snapshot())
}

func TestNewP2PNodeReleasesUDPPortOnDiscoveryFailure(t *testing.T) {
	addr, err := createUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)

	var bound *net.UDPAddr
	cause := errors.New("mDNS setup failed")
	discover := func(actualAddr *net.UDPAddr, _ metadata.PeerId, _ string) (discovery.Discovery, error) {
		bound = actualAddr
		return nil, cause
	}
	n, err := newP2PNode(addr, testDocuments(t), net.ListenUDP, mockOpenReader, discover, nil)
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("loopback UDP unavailable: %v", err)
	}
	require.Nil(t, n)
	require.ErrorIs(t, err, cause)
	require.NotNil(t, bound)
	require.NotZero(t, bound.Port)

	conn, err := net.ListenUDP("udp", bound)
	require.NoError(t, err)
	require.NoError(t, conn.Close())
}

func TestNewP2PNodeStoresAndAdvertisesIdentity(t *testing.T) {
	addr, err := createUDPAddress(nodeTestIP, 1234)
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
		nil,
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
	hostname, err := os.Hostname()
	require.NoError(t, err)
	wantName := strings.TrimSuffix(strings.TrimSuffix(hostname, "."), ".local")
	require.NotEmpty(t, wantName)
	require.Equal(t, wantName, profile.DisplayName)
	require.Equal(t, profile.DisplayName, receivedName)
}

func TestNewP2PNodeRestoresIdentity(t *testing.T) {
	addr1, err := createUDPAddress(nodeTestIP, 1111)
	require.NoError(t, err)

	addr2, err := createUDPAddress(nodeTestIP, 2222)
	require.NoError(t, err)

	dir := t.TempDir()
	docs := testDocumentsIn(t, dir)
	node1, err := newP2PNode(addr1, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
	require.NoError(t, err)
	node1.Cleanup()
	docs = testDocumentsIn(t, dir)

	node2, err := newP2PNode(addr2, docs, mockListen, mockOpenReader, newNoopMDNSDiscovery, nil)
	require.NoError(t, err)
	t.Cleanup(node2.Cleanup)

	assert.Equal(t, node1.NodeID(), node2.NodeID())
	assert.Equal(t, node1.identity.Fingerprint(), node2.identity.Fingerprint())
	saved, err := docs.Profile.Read()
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
			n, err := newP2PNode(&net.UDPAddr{}, testDocumentsIn(t, dir), listen, mockOpenReader, newNoopMDNSDiscovery, nil)
			require.ErrorContains(t, err, tc.want)
			require.NotErrorAs(t, err, new(*IncompleteIdentityError))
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

func TestNewP2PNodeRejectsInvalidAddressBeforeOpeningProfile(t *testing.T) {
	for _, options := range []NodeOptions{
		{IP: nodeTestIP, Port: -1},
		{IP: nodeTestIP, Port: 65536},
		{IP: "invalid address", Port: 1234},
	} {
		dir := filepath.Join(t.TempDir(), "profile")
		options.ProfileDir = dir
		options.KeyStore = documents.KeyStoreFile
		n, err := NewP2PNode(options)
		require.Nil(t, n)
		require.ErrorContains(t, err, "resolve local UDP address")
		_, err = os.Stat(dir)
		require.ErrorIs(t, err, os.ErrNotExist)
	}
}

func TestNewP2PNodeResolvesAddressAndReturnsBoundPort(t *testing.T) {
	n, err := NewP2PNode(NodeOptions{
		IP:         nodeTestIP,
		Port:       0,
		ProfileDir: t.TempDir(),
		KeyStore:   documents.KeyStoreFile,
	})
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("loopback UDP unavailable: %v", err)
	}
	require.NoError(t, err)
	t.Cleanup(n.Cleanup)

	addr := n.LocalAddr()
	require.True(t, addr.IP.Equal(net.ParseIP(nodeTestIP)))
	require.NotZero(t, addr.Port)
	port := addr.Port
	addr.Port = 0
	addr.IP[0] ^= 0xff
	require.Equal(t, port, n.LocalAddr().Port)
	require.True(t, n.LocalAddr().IP.Equal(net.ParseIP(nodeTestIP)))
}

func TestWildcardMDNSIPs(t *testing.T) {
	addresses := []net.Addr{
		&net.IPAddr{IP: net.ParseIP("0.0.0.0")},
		&net.IPAddr{IP: net.ParseIP("::")},
		&net.IPAddr{IP: net.ParseIP("127.0.0.1")},
		&net.IPAddr{IP: net.ParseIP("::1")},
		&net.IPAddr{IP: net.ParseIP("192.168.1.5")},
		&net.IPAddr{IP: net.ParseIP("fe80::1234")},
		&net.IPAddr{IP: net.ParseIP("224.0.0.251")},
	}
	require.Equal(t, []net.IP{net.ParseIP("192.168.1.5"), net.ParseIP("fe80::1234")}, wildcardMDNSIPs(addresses, false))
	require.Equal(t, []net.IP{net.ParseIP("192.168.1.5")}, wildcardMDNSIPs(addresses, true))
	require.Equal(t, []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, wildcardMDNSIPs(addresses[:4], false))
	require.Empty(t, wildcardMDNSIPs(addresses[:2], false))
}

func TestNewP2PNodeWithWildcardAddress(t *testing.T) {
	n, err := NewP2PNode(NodeOptions{
		ProfileDir: t.TempDir(),
		KeyStore:   documents.KeyStoreFile,
	})
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("UDP unavailable: %v", err)
	}
	require.NoError(t, err)
	t.Cleanup(n.Cleanup)
	require.True(t, n.LocalAddr().IP.IsUnspecified())
	require.NotZero(t, n.LocalAddr().Port)
}
