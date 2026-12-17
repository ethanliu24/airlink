package node

import (
	"airlink/internal/discovery"
	"airlink/internal/event"
	"airlink/internal/file"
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

	"github.com/quic-go/quic-go"
)

type NodeId = metadata.PeerId

type udpListenFunc func(network string, address *net.UDPAddr) (*net.UDPConn, error)

type P2PNode struct {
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

	profileDocument      *storage.Document[ProfileDocument]
	trustedPeersDocument *storage.Document[TrustedPeersDocument]

	cancelPeerDiscovery context.CancelFunc
	discoveryMu         sync.Mutex
}

func CreateUDPAddress(ip string, port int) (*net.UDPAddr, error) {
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

func NewP2PNode(addr *net.UDPAddr) (*P2PNode, error) {
	keyStore := os.Getenv(metadata.KeyStoreEnvVar)
	docs, err := openDocuments(keyStore)
	if err != nil {
		return nil, err
	}

	return newP2PNode(addr, docs, net.ListenUDP, file.OpenReader, newMDNSDiscovery)
}

// NewP2PNodeIn starts construction with an explicit profile directory.
func NewP2PNodeIn(addr *net.UDPAddr, dir, keyStore string) (*P2PNode, error) {
	docs, err := openDocumentsIn(dir, keyStore)
	if err != nil {
		return nil, err
	}
	return newP2PNode(addr, docs, net.ListenUDP, file.OpenReader, newMDNSDiscovery)
}

func newMDNSDiscovery(addr *net.UDPAddr, id metadata.PeerId, displayName string) (discovery.Discovery, error) {
	uniqueInstanceName := metadata.MDNSInstancePrefix + string(id)

	info := []string{
		metadata.MDNSPeerIDTXTKey + "=" + string(id),
		metadata.MDNSPeerNameTXTKey + "=" + displayName,
		metadata.MDNSProtocolVersionTXTKey + "=" + metadata.MDNSProtocolVersion,
	}

	return discovery.NewMDNSDiscovery(
		uniqueInstanceName,
		metadata.MDNSServiceName,
		metadata.MDNSDomainName,
		"", // Let the library determine the host FQDN.
		addr.Port,
		[]net.IP{addr.IP}, // Advertise the actual listening IP.
		info,
	)
}

func newP2PNode(
	addr *net.UDPAddr,
	documents *documents,
	listen udpListenFunc,
	openReader file.OpenReaderFunc,
	discoverMDNS discovery.DiscoverMDNSFunc,
) (*P2PNode, error) {
	profile, identity, err := documents.loadOrCreateIdentity()
	if err != nil {
		return nil, err
	}

	udpConn, err := listen(addr.Network(), addr)
	if err != nil {
		slog.Error("could not listen on UDP address", "address", addr, "err", err)
		return nil, err
	}

	boundAddr := addr
	if localAddr, ok := udpConn.LocalAddr().(*net.UDPAddr); ok {
		boundAddr = localAddr
	}

	mdnsDiscovery, err := discoverMDNS(boundAddr, profile.NodeId, profile.DisplayName)
	if err != nil {
		return nil, err
	}

	clientTLS := identity.TLSConfig()
	clientTLS.InsecureSkipVerify = true

	serverTLS := identity.TLSConfig()
	serverTLS.ClientAuth = tls.RequireAnyClientCert

	quicConfig := getQuicConfig()
	ctx, cancel := context.WithCancel(context.Background())

	nodeEventManager := event.NewManager()
	appEventManager := event.NewManager()
	quicTransport := &quic.Transport{Conn: udpConn}
	transferManager := transfer.NewManager(
		boundAddr,
		profile.DisplayName,
		openReader,
		appEventManager.EmitEvent,
		nodeEventManager.EmitEvent,
		documents.checkPeerTrust,
		ctx,
		cancel,
	)

	verifyPeerTrust := func(peer *security.PeerIdentity) error {
		_, err := documents.checkPeerTrust(peer)
		return err
	}

	receiver := transport.NewReceiver(profile.NodeId, quicTransport, transferManager.Receive, verifyPeerTrust)
	sender := transport.NewSender(profile.NodeId, quicTransport, transferManager.Send, verifyPeerTrust)

	peerManager, err := discovery.NewPeerManager(profile.NodeId, mdnsDiscovery)
	if err != nil {
		cancel()
		udpConn.Close()
		return nil, err
	}

	node := &P2PNode{
		nodeId:     profile.NodeId,
		addr:       boundAddr,
		identity:   identity,
		clientTLS:  clientTLS,
		serverTLS:  serverTLS,
		quicConfig: quicConfig,

		transport: quicTransport,
		receiver:  receiver,
		sender:    sender,

		appEventManager:  appEventManager,
		nodeEventManager: nodeEventManager,
		transferManager:  transferManager,
		peerManager:      peerManager,

		profileDocument:      documents.profile,
		trustedPeersDocument: documents.trustedPeers,
	}

	if err := nodeEventManager.RegisterEventHandler(node.nodeEventHandler()); err != nil {
		cancel()
		_ = udpConn.Close()
		return nil, err
	}

	return node, nil
}
