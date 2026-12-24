package node

import (
	"airlink/internal/discovery"
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"
	"airlink/internal/transfer"
	"airlink/internal/transport"
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

type NodeId = metadata.PeerId

type udpListenFunc func(network string, address *net.UDPAddr) (*net.UDPConn, error)

type P2PNode struct {
	logger     *slog.Logger
	nodeId     NodeId
	addr       net.Addr
	identity   *security.Identity
	clientTLS  *tls.Config
	serverTLS  *tls.Config
	quicConfig *quic.Config

	transport *quic.Transport
	receiver  transport.Receiver
	sender    transport.Sender

	appEventManager  *event.Manager
	nodeEventManager *event.Manager
	transferManager  *transfer.Manager
	peerManager      *discovery.PeerManager
	discoveryLogger  *slog.Logger

	profileDocument      *storage.Document[documents.ProfileDocument]
	trustedPeersDocument *storage.Document[documents.TrustedPeersDocument]
	settingsDocument     *storage.Document[documents.SettingsDocument]

	lifecycleMu         sync.Mutex
	discoveryOps        sync.Mutex
	pendingVisibility   *bool // settings written before startup, guarded by discoveryOps
	shutdownOnce        sync.Once
	workers             sync.WaitGroup
	started             bool
	closing             bool
	listening           bool
	cancelRuntime       context.CancelFunc
	cancelPeerDiscovery context.CancelFunc
	discoveryDone       chan struct{}
	trustWarnings       map[NodeId]time.Time
}

type NodeOptions struct {
	// ProfileDir is an absolute path. Empty uses the user configuration directory.
	ProfileDir string

	// KeyStore selects "file" or "keyring". With the default profile directory,
	// an empty value consults AIRLINK_KEY_STORE before using the platform default.
	KeyStore documents.KeyStore

	Logger *slog.Logger

	// IP is the local listening IP or hostname. Empty
	IP   string // "" binds all available interfaces.
	Port int    // 0 lets the OS choose an available port.
}

func createUDPAddress(ip string, port int) (*net.UDPAddr, error) {
	addr := net.JoinHostPort(ip, fmt.Sprintf("%d", port))
	return net.ResolveUDPAddr("udp", addr)
}

func getQuicConfig() *quic.Config {
	return &quic.Config{
		MaxIdleTimeout:                 metadata.QUICMaxIdleTimeout,
		KeepAlivePeriod:                metadata.QUICKeepAlivePeriod,
		InitialStreamReceiveWindow:     metadata.QUICInitialStreamReceiveWindow,
		MaxStreamReceiveWindow:         metadata.QUICMaxStreamReceiveWindow,
		InitialConnectionReceiveWindow: metadata.QUICInitialConnectionReceiveWindow,
		MaxConnectionReceiveWindow:     metadata.QUICMaxConnectionReceiveWindow,
		MaxIncomingStreams:             metadata.QUICMaxIncomingStreams,
		MaxIncomingUniStreams:          metadata.QUICMaxIncomingUniStreams,
	}
}

func NewP2PNode(options NodeOptions) (*P2PNode, error) {
	var docs *store
	var err error

	addr, err := createUDPAddress(options.IP, options.Port)
	if err != nil {
		return nil, fmt.Errorf("resolve local UDP address: %w", err)
	}

	if options.ProfileDir == "" {
		keyStore := options.KeyStore
		if keyStore == "" {
			keyStore = documents.KeyStore(os.Getenv(metadata.KeyStoreEnvVar))
		}

		docs, err = openDocuments(keyStore)
	} else {
		docs, err = openDocumentsIn(options.ProfileDir, options.KeyStore)
	}

	if err != nil {
		return nil, err
	}

	return newP2PNode(addr, docs, net.ListenUDP, file.OpenReader, newMDNSDiscovery, options.Logger)
}

func (n *P2PNode) LocalAddr() *net.UDPAddr {
	addr := *n.addr.(*net.UDPAddr)
	addr.IP = append(net.IP(nil), addr.IP...)
	return &addr
}

func newMDNSDiscovery(addr *net.UDPAddr, id metadata.PeerId, displayName string) (discovery.Discovery, error) {
	ips := []net.IP{addr.IP}
	if len(addr.IP) == 0 || addr.IP.IsUnspecified() {
		addresses, err := net.InterfaceAddrs()
		if err != nil {
			return nil, fmt.Errorf("list local network addresses: %w", err)
		}

		ips = wildcardMDNSIPs(addresses, addr.IP.To4() != nil)
		if len(ips) == 0 {
			return nil, fmt.Errorf("no local IP addresses available for mDNS discovery")
		}
	}

	uniqueInstanceName := metadata.MDNSInstancePrefix + string(id)

	info := []string{
		metadata.MDNSPeerIDTXTKey + "=" + string(id),
		metadata.MDNSPeerNameTXTKey + "=" + displayName,
		fmt.Sprintf("%s=%d", metadata.MDNSProtocolVersionTXTKey, metadata.MDNSProtocolVersion),
	}

	return discovery.NewMDNSDiscovery(
		uniqueInstanceName,
		metadata.MDNSServiceName,
		metadata.MDNSDomainName,
		"", // Let the library determine the host FQDN.
		addr.Port,
		ips,
		info,
	)
}

// wildcardMDNSIPs selects concrete addresses for a wildcard listener's mDNS records.
func wildcardMDNSIPs(addresses []net.Addr, ipv4Only bool) []net.IP {
	var ips, loopback []net.IP
	for _, address := range addresses {
		var ip net.IP
		switch address := address.(type) {
		case *net.IPNet:
			ip = address.IP
		case *net.IPAddr:
			ip = address.IP
		}

		if ipv4Only && ip.To4() == nil {
			continue
		}

		if ip.IsLoopback() {
			loopback = append(loopback, ip)
		} else if ip.IsGlobalUnicast() || ip.IsLinkLocalUnicast() {
			ips = append(ips, ip)
		}
	}

	if len(ips) == 0 {
		return loopback
	}

	return ips
}

func (n *P2PNode) attachDocumentHooks() error {
	if err := n.settingsDocument.ValidateHook(documents.ValidateSettings); err != nil {
		return err
	}

	if err := n.settingsDocument.AfterWriteHook(func(settings *documents.SettingsDocument) error {
		return n.applySettingsVisibility(settings.VisibleOnNetwork)
	}); err != nil {
		return err
	}

	return nil
}

func newP2PNode(
	addr *net.UDPAddr,
	docs *store,
	listen udpListenFunc,
	openReader file.OpenReaderFunc,
	discoverMDNS discovery.DiscoverMDNSFunc,
	logger *slog.Logger,
) (*P2PNode, error) {
	logger = logging.Node(logger)

	profile, identity, err := docs.LoadOrCreateIdentity()
	if err != nil {
		return nil, err
	}

	udpConn, err := listen(addr.Network(), addr)
	if err != nil {
		return nil, fmt.Errorf("bind UDP socket: %w", err)
	}

	built := false
	defer func() {
		if !built {
			_ = udpConn.Close()
		}
	}()

	boundAddr := addr
	if localAddr, ok := udpConn.LocalAddr().(*net.UDPAddr); ok {
		boundAddr = localAddr
	}

	mdnsDiscovery, err := discoverMDNS(boundAddr, profile.NodeId, profile.DisplayName)
	if err != nil {
		return nil, fmt.Errorf("set up mDNS discovery: %w", err)
	}

	peerManager, err := discovery.NewPeerManager(profile.NodeId, mdnsDiscovery)
	if err != nil {
		return nil, fmt.Errorf("set up peer manager: %w", err)
	}

	clientTLS := identity.TLSConfig()
	clientTLS.InsecureSkipVerify = true

	serverTLS := identity.TLSConfig()
	serverTLS.ClientAuth = tls.RequireAnyClientCert

	quicConfig := getQuicConfig()
	ctx, cancel := context.WithCancel(context.Background())
	runtimeCtx, cancelRuntime := context.WithCancel(context.Background())

	nodeEventManager := event.NewManager(
		runtimeCtx,
		logger.With("manager_role", "node"),
	)

	appEventManager := event.NewManager(
		runtimeCtx,
		logger.With("manager_role", "app"),
	)

	quicTransport := &quic.Transport{Conn: udpConn}
	checkPeerTrust := func(peer *security.PeerIdentity) (bool, error) {
		return documents.CheckPeerTrust(docs.TrustedPeers, peer)
	}
	transferManager := transfer.NewManager(
		boundAddr,
		profile.DisplayName,
		openReader,
		appEventManager.EmitEvent,
		nodeEventManager.EmitEvent,
		checkPeerTrust,
		docs.Settings,
		docs.TransferHistory,
		ctx,
		cancel,
		logger,
	)

	verifyPeerTrust := func(peer *security.PeerIdentity) error {
		_, err := checkPeerTrust(peer)
		return err
	}

	node := &P2PNode{
		logger:     logging.Component(logger, "node"),
		nodeId:     profile.NodeId,
		addr:       boundAddr,
		identity:   identity,
		clientTLS:  clientTLS,
		serverTLS:  serverTLS,
		quicConfig: quicConfig,

		transport: quicTransport,
		sender:    transport.NewSender(profile.NodeId, quicTransport, transferManager.Send, verifyPeerTrust, logger),

		appEventManager:  appEventManager,
		nodeEventManager: nodeEventManager,
		transferManager:  transferManager,
		peerManager:      peerManager,
		discoveryLogger:  logging.Component(logger, "discovery"),

		profileDocument:      docs.Profile,
		trustedPeersDocument: docs.TrustedPeers,
		settingsDocument:     docs.Settings,

		cancelRuntime: cancelRuntime,
		trustWarnings: make(map[NodeId]time.Time),
	}

	if err := node.attachDocumentHooks(); err != nil {
		cancel()
		cancelRuntime()
		return nil, fmt.Errorf("attach document hooks: %w", err)
	}

	node.receiver = transport.NewReceiver(
		runtimeCtx,
		profile.NodeId,
		quicTransport,
		transferManager.Receive,
		verifyPeerTrust,
		node.receivingUnavailable,
		node.peerTrustChanged,
		logger,
	)

	if err := nodeEventManager.RegisterEventHandler(node.nodeEventHandler()); err != nil {
		cancel()
		cancelRuntime()
		return nil, fmt.Errorf("register node event handler: %w", err)
	}

	built = true
	return node, nil
}
