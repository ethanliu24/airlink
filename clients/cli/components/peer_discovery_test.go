package components

import (
	"airlink/internal/discovery"
	"fmt"
	"net"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func discoveredPeer(id, name, address string) discovery.PeerRecord {
	addr, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		panic(err)
	}
	return discovery.PeerRecord{Peer: discovery.Peer{Id: id, Name: name, Address: addr}}
}

func TestPeerDiscoveryViewAndSelection(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	picker := NewPeerDiscovery("", "")
	picker.SetPeers([]discovery.PeerRecord{
		discoveredPeer(id, "MacBook", "192.168.1.12:2222"),
		discoveredPeer("another-peer", "Desktop", "192.168.1.24:2222"),
	})
	view := ansi.Strip(picker.View(54, 8))
	for _, text := range []string{"DEVICE", "ADDRESS", "PEER ID", "Desktop", "MacBook", "192.168.1.12:2222", "…", "2 peers detected"} {
		if !strings.Contains(view, text) {
			t.Errorf("view missing %q: %s", text, view)
		}
	}
	if strings.Contains(view, id) || strings.Index(view, "Desktop") > strings.Index(view, "MacBook") {
		t.Fatalf("expected sorted devices and truncated peer ID: %s", view)
	}
	picker.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	cmd := picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected a peer selection")
	}
	msg, ok := cmd().(DiscoveredPeerSelectedMsg)
	if !ok || msg.Picker != picker || msg.PeerID != id || msg.PeerAddr != "192.168.1.12:2222" {
		t.Fatalf("selection = %+v, want complete peer ID and address", msg)
	}
}

func TestPeerDiscoveryShowsFullIDWhenSpaceAllows(t *testing.T) {
	const id = "12345678-1234-1234-1234-123456789abc"
	picker := NewPeerDiscovery("", "")
	picker.SetPeers([]discovery.PeerRecord{
		discoveredPeer(id, "MacBook", "192.168.1.12:2222"),
	})
	for _, width := range []int{66, 72, 80} {
		view := ansi.Strip(picker.View(width, 8))
		for _, text := range []string{"MacBook", "192.168.1.12:2222", id} {
			if !strings.Contains(view, text) {
				t.Errorf("view at width %d missing %q: %s", width, text, view)
			}
		}
	}
	picker.SetPeers([]discovery.PeerRecord{
		discoveredPeer(id, "A device with a particularly long display name", "192.168.1.12:2222"),
	})
	if view := ansi.Strip(picker.View(80, 8)); !strings.Contains(view, id) {
		t.Fatalf("long device name hid the peer ID: %s", view)
	}
}

func TestPeerDiscoveryPreservesSelectionOnRefresh(t *testing.T) {
	picker := NewPeerDiscovery("", "")
	first := discoveredPeer("first", "Alpha", "127.0.0.1:2222")
	second := discoveredPeer("second", "Bravo", "127.0.0.1:3333")
	newPeer := discoveredPeer("new", "Aardvark", "127.0.0.1:4444")
	picker.SetPeers([]discovery.PeerRecord{first, second})
	picker.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	picker.SetPeers([]discovery.PeerRecord{second, newPeer, first})
	msg := picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})().(DiscoveredPeerSelectedMsg)
	if msg.PeerID != "second" {
		t.Fatalf("refresh changed selection to %q", msg.PeerID)
	}
	picker.SetPeers([]discovery.PeerRecord{newPeer})
	msg = picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter})().(DiscoveredPeerSelectedMsg)
	if msg.PeerID != "new" {
		t.Fatal("selection did not fall back to a remaining peer")
	}
	picker.SetPeers(nil)
	if picker.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) != nil {
		t.Fatal("empty table allowed selection")
	}
}

func TestPeerDiscoveryFiltersProvidedRecipient(t *testing.T) {
	first := discoveredPeer("first", "Alpha", "127.0.0.1:2222")
	second := discoveredPeer("second", "Bravo", "127.0.0.1:3333")
	for _, picker := range []*PeerDiscovery{
		NewPeerDiscovery("second", ""),
		NewPeerDiscovery("", "127.0.0.1:3333"),
	} {
		picker.SetPeers([]discovery.PeerRecord{first, second})
		if len(picker.peers) != 1 || picker.peers[0].Id != "second" {
			t.Fatalf("unexpected filtered peers: %+v", picker.peers)
		}
	}
}

func TestPeerDiscoveryFitsAvailableSpace(t *testing.T) {
	picker := NewPeerDiscovery("", "")
	for _, populated := range []bool{false, true} {
		if populated {
			picker.SetPeers([]discovery.PeerRecord{
				discoveredPeer("a", "Device with a long name", "[2001:db8:1234:5678:1234:5678:1234:5678]:2222"),
				discoveredPeer("b", "Second", "127.0.0.1:3333"),
			})
		}
		for _, size := range [][2]int{{54, 9}, {80, 15}, {30, 3}, {10, 2}, {1, 1}, {0, 0}} {
			view := picker.View(size[0], size[1])
			if view == "" && size[1] == 0 {
				continue
			}
			if width, height := lipgloss.Size(view); width > size[0] || height > size[1] {
				t.Errorf("view %dx%d exceeds %dx%d", width, height, size[0], size[1])
			}
		}
	}
}

func TestPeerDiscoveryFillsPage(t *testing.T) {
	picker := NewPeerDiscovery("", "")
	for _, records := range [][]discovery.PeerRecord{
		nil,
		{discoveredPeer("a", "MacBook", "192.168.1.12:2222")},
	} {
		picker.SetPeers(records)
		view := ansi.Strip(picker.View(54, 12))
		if width, height := lipgloss.Size(view); width != 54 || height != 12 {
			t.Fatalf("table rendered %dx%d, want 54x12", width, height)
		}
		lines := strings.Split(view, "\n")
		if !strings.Contains(lines[1], "────") || !strings.Contains(lines[10], "Scanning") || !strings.Contains(lines[11], "enter send") {
			t.Fatalf("expected header divider and footer at the bottom: %q", view)
		}
	}

	var records []discovery.PeerRecord
	for i := range 30 {
		records = append(records, discoveredPeer(fmt.Sprintf("peer-%02d", i), fmt.Sprintf("Device %02d", i), "192.168.1.12:2222"))
	}
	picker.SetPeers(records)
	picker.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	view := ansi.Strip(picker.View(54, 10))
	if !strings.Contains(view, "Device 29") || strings.Contains(view, "Device 00") || lipgloss.Height(view) != 10 {
		t.Fatalf("expected selected peer to scroll into the full-height table: %q", view)
	}
}

func TestPeerDiscoveryRowPadding(t *testing.T) {
	picker := NewPeerDiscovery("", "")
	picker.SetPeers([]discovery.PeerRecord{
		discoveredPeer("a", "Alpha", "192.168.1.12:2222"),
		discoveredPeer("b", "Bravo", "192.168.1.24:2222"),
	})
	lines := strings.Split(ansi.Strip(picker.View(54, 12)), "\n")
	if !strings.HasPrefix(lines[0], "  DEVICE") || !strings.Contains(lines[2], "Alpha") || !strings.Contains(lines[3], "Bravo") {
		t.Fatalf("expected horizontal padding and compact single-line rows: %q", lines)
	}
	if strings.TrimSpace(lines[9]) != "" || !strings.Contains(lines[10], "Scanning") {
		t.Fatal("expected a gap above the discovery status")
	}
}
