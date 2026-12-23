package transfer

import (
	"airlink/clients/cli/components"
	"airlink/internal/discovery"
	"net"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRefreshPeerDiscovery(t *testing.T) {
	var model Model
	picker := components.NewPeerDiscovery("", "")
	if cmd := model.refreshPeerDiscovery(picker); cmd != nil {
		t.Fatal("refresh without a peer snapshot should return no command")
	}
	model.PeerSnapshot = func() []discovery.PeerRecord {
		return []discovery.PeerRecord{{Peer: discovery.Peer{
			Id: "peer", Name: "Desktop", Address: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9000},
		}}}
	}
	cmd := model.refreshPeerDiscovery(picker)
	selection := picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || selection == nil {
		t.Fatal("refresh should populate the picker and schedule another refresh")
	}
	peer := selection().(components.DiscoveredPeerSelectedMsg)
	if peer.Picker != picker || peer.PeerID != "peer" || peer.PeerAddr != "127.0.0.1:9000" {
		t.Fatalf("unexpected selected peer: %+v", peer)
	}
	msg := cmd().(PeerDiscoveryRefreshMsg)
	if msg.Picker != picker {
		t.Fatal("scheduled refresh should identify its originating picker")
	}
}
