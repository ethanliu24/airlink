package model

import (
	"airlink/clients/cli/components"
	"time"

	tea "charm.land/bubbletea/v2"
)

type peerDiscoveryRefreshMsg struct {
	picker *components.PeerDiscovery
}

// The node owns mDNS polling. The page only refreshes its cached peer snapshot.
func (m *Model) refreshPeerDiscovery(picker *components.PeerDiscovery) tea.Cmd {
	if m.peerSnapshot == nil {
		return nil
	}
	picker.SetPeers(m.peerSnapshot())
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return peerDiscoveryRefreshMsg{picker: picker}
	})
}
