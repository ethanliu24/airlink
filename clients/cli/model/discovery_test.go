package model

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/sections"
	"airlink/internal/discovery"
	"net"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPeerDiscoveryRefreshesPendingPage(t *testing.T) {
	m := newTestModel(80, 24, true)
	var peers []discovery.PeerRecord
	m.peerSnapshot = func() []discovery.PeerRecord { return peers }

	_, cmd := m.Update(&commands.TransferSendMsg{AbsPath: "/photo.jpg"})
	picker := m.pageSecState.Transfers.PeerDiscovery
	if cmd == nil || picker == nil || m.focusedSection != pageSection {
		t.Fatal("expected discovery page and refresh command")
	}
	if view := sections.ViewPage(m.pageSecState, 58, 15); !strings.Contains(view, "No matching peers") {
		t.Fatalf("missing empty state: %q", view)
	}

	peers = []discovery.PeerRecord{{Peer: discovery.Peer{
		Id: "peer-id", Name: "MacBook", Address: &net.UDPAddr{IP: net.ParseIP("192.168.1.12"), Port: 2222},
	}}}
	_, next := m.Update(peerDiscoveryRefreshMsg{picker: picker})
	if next == nil || !strings.Contains(sections.ViewPage(m.pageSecState, 58, 15), "MacBook") {
		t.Fatal("live refresh did not update the table")
	}

	// A refresh belonging to a replaced workflow must not affect the new one.
	m.Update(&commands.TransferSendMsg{AbsPath: "/another.jpg", PeerId: "different-peer"})
	if _, cmd := m.Update(peerDiscoveryRefreshMsg{picker: picker}); cmd != nil {
		t.Fatal("stale refresh scheduled another timer")
	}
	if view := sections.ViewPage(m.pageSecState, 58, 15); strings.Contains(view, "MacBook") {
		t.Fatal("peer that does not match the new request appeared in the table")
	}
	if _, cmd := m.Update(components.DiscoveredPeerSelectedMsg{Picker: picker, PeerID: "peer-id", PeerAddr: "192.168.1.12:2222"}); cmd != nil {
		t.Fatal("stale selection scheduled a transfer")
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.focusedSection != commandSection {
		t.Fatal("escape did not return focus to the command")
	}
}
