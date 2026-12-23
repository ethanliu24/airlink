package transfer

import (
	"airlink/clients/cli/components"
	"time"

	tea "charm.land/bubbletea/v2"
)

type PeerDiscoveryRefreshMsg struct {
	Picker *components.PeerDiscovery
}

// The node owns mDNS polling. The page only refreshes its cached peer snapshot.
func (c *Model) refreshPeerDiscovery(picker *components.PeerDiscovery) tea.Cmd {
	if c.PeerSnapshot == nil {
		return nil
	}
	picker.SetPeers(c.PeerSnapshot())
	return tea.Tick(time.Second, func(time.Time) tea.Msg {
		return PeerDiscoveryRefreshMsg{Picker: picker}
	})
}
