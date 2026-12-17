package discovery

import (
	"airlink/internal/metadata"
	"context"
	"net"
)

type Peer struct {
	Id      metadata.PeerId
	Name    string
	Address *net.UDPAddr
}

type Advertiser interface {
	Start() error
	Stop() error
}

type Querier interface {
	Discover(context.Context) ([]Peer, error)
}

type Discovery interface {
	Advertiser
	Querier
}
