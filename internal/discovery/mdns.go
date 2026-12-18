package discovery

import (
	"airlink/internal/metadata"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"

	"github.com/hashicorp/mdns"
)

var (
	ErrMDNSServiceNil       = errors.New("mdns service is nil")
	ErrMDNSDiscoveryStarted = errors.New("mdns discovery is already started")
)

type DiscoverMDNSFunc func(*net.UDPAddr, metadata.PeerId, string) (Discovery, error)

type mdnsServer interface {
	Shutdown() error
}

type MDNSServiceEntry = mdns.ServiceEntry

type newMDNSServerFunc func(*mdns.Config) (mdnsServer, error)

type mdnsLookupFunc func(context.Context, string, chan *MDNSServiceEntry) error

type MDNSDiscovery struct {
	service   *mdns.MDNSService
	server    mdnsServer
	newServer newMDNSServerFunc
	lookup    mdnsLookupFunc
	mu        sync.Mutex
}

func (d *MDNSDiscovery) Start() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.service == nil {
		return ErrMDNSServiceNil
	}

	if d.server != nil {
		return nil
	}

	server, err := d.newServer(&mdns.Config{Zone: d.service})
	if err != nil {
		return err
	}

	d.server = server
	return nil
}

func (d *MDNSDiscovery) Stop() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.server == nil {
		return nil
	}

	err := d.server.Shutdown()
	if err != nil {
		return err
	}

	d.server = nil
	return nil
}

func (d *MDNSDiscovery) Discover(ctx context.Context) ([]Peer, error) {
	entries := make(chan *MDNSServiceEntry, metadata.MDNSEntriesDefaultBufferSize)
	lookupDone := make(chan error, 1)

	go func() {
		err := d.lookup(ctx, metadata.MDNSServiceName, entries)
		close(entries)
		lookupDone <- err
	}()

	peers := make([]Peer, 0)
	for entry := range entries {
		peer, ok := mdnsEntryToPeer(entry)
		if !ok {
			continue
		}

		peers = append(peers, *peer)
	}

	err := <-lookupDone

	return peers, err
}

func mdnsTXTValue(fields []string, key string) (string, bool) {
	var value string
	found := false

	for _, field := range fields {
		fieldKey, fieldValue, ok := strings.Cut(field, "=")
		if !ok || !strings.EqualFold(fieldKey, key) {
			continue
		}

		// Reject ambiguous duplicate metadata.
		if found {
			return "", false
		}

		value = fieldValue
		found = true
	}

	return value, found
}

func isAirlinkServiceEntry(name string) bool {
	name = strings.TrimSuffix(
		strings.ToLower(strings.TrimSpace(name)),
		".",
	)

	serviceSuffix := "." +
		strings.TrimSuffix(strings.ToLower(metadata.MDNSServiceName), ".") +
		"." +
		strings.TrimSuffix(strings.ToLower(metadata.MDNSDomainName), ".")

	return strings.HasSuffix(name, serviceSuffix)
}

func mdnsEntryToPeer(entry *MDNSServiceEntry) (*Peer, bool) {
	if entry == nil || !isAirlinkServiceEntry(entry.Name) {
		return nil, false
	}

	name, ok := mdnsTXTValue(entry.InfoFields, metadata.MDNSPeerNameTXTKey)
	if !ok || strings.TrimSpace(name) == "" {
		return nil, false
	}

	id, ok := mdnsTXTValue(entry.InfoFields, metadata.MDNSPeerIDTXTKey)
	if !ok || strings.TrimSpace(id) == "" {
		return nil, false
	}

	versionText, ok := mdnsTXTValue(entry.InfoFields, metadata.MDNSProtocolVersionTXTKey)
	if !ok {
		return nil, false
	}

	version, err := strconv.ParseUint(versionText, 10, 32)
	if err != nil || uint32(version) != metadata.MDNSProtocolVersion {
		return nil, false
	}

	// Prefer IPv4, falling back to IPv6.
	ip := entry.AddrV4
	zone := ""

	if len(ip) == 0 {
		ip = entry.AddrV6

		if entry.AddrV6IPAddr != nil {
			zone = entry.AddrV6IPAddr.Zone
		}
	}

	if len(ip) == 0 || entry.Port <= 0 || entry.Port > 65535 {
		return nil, false
	}

	return &Peer{
		Id:   metadata.PeerId(id),
		Name: name,
		Address: &net.UDPAddr{
			IP:   append(net.IP(nil), ip...),
			Port: entry.Port,
			Zone: zone,
		},
	}, true
}

func NewMDNSDiscovery(
	name string,
	serviceName string,
	domainName string,
	hostName string,
	port int,
	ips []net.IP,
	info []string,
) (*MDNSDiscovery, error) {
	service, err := mdns.NewMDNSService(name, serviceName, domainName, hostName, port, ips, info)
	if err != nil {
		return nil, err
	}

	// The library can print unfiltered peer data. Scope its output to this instance.
	discardLogger := log.New(io.Discard, "", 0)
	return newMDNSDiscovery(
		service,
		func(config *mdns.Config) (mdnsServer, error) {
			config.Logger = discardLogger
			return mdns.NewServer(config)
		},
		func(ctx context.Context, service string, entries chan *MDNSServiceEntry) error {
			params := mdns.DefaultParams(service)
			params.Entries = entries
			params.Logger = discardLogger
			return mdns.QueryContext(ctx, params)
		},
	), nil
}

func newMDNSDiscovery(
	service *mdns.MDNSService,
	newServer newMDNSServerFunc,
	lookup mdnsLookupFunc,
) *MDNSDiscovery {
	return &MDNSDiscovery{
		service:   service,
		newServer: newServer,
		lookup:    lookup,
	}
}
