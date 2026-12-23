package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/internal/node"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestSendDelegatesMissingArguments(t *testing.T) {
	const peerID = "12345678-1234-1234-1234-123456789abc"
	const peerAddr = "127.0.0.1:9000"
	path := filepath.Join(t.TempDir(), "photo.jpg")
	for _, msg := range []commands.TransferSendMsg{
		{}, {AbsPath: path}, {PeerId: peerID}, {PeerAddr: peerAddr},
		{AbsPath: path, PeerId: peerID}, {AbsPath: path, PeerAddr: peerAddr}, {PeerId: peerID, PeerAddr: peerAddr},
		{AbsPath: path, PeerId: peerID, PeerAddr: peerAddr},
	} {
		stub := &testSendNode{send: func(id string, addr *net.UDPAddr, file string) (string, error) {
			if id != msg.PeerId || file != msg.AbsPath || (addr == nil && msg.PeerAddr != "") || (addr != nil && addr.String() != msg.PeerAddr) {
				t.Fatalf("engine received unexpected arguments: %q %v %q", id, addr, file)
			}
			return "engine-transfer", nil
		}}
		if id, err := Send(stub, msg); id != "engine-transfer" || err != nil {
			t.Fatalf("unexpected result: %q %v", id, err)
		}
	}
}

func TestSendDelegatesValidationToEngine(t *testing.T) {
	valid := commands.TransferSendMsg{
		AbsPath:  filepath.Join(t.TempDir(), "file.txt"),
		PeerId:   "12345678-1234-1234-1234-123456789abc",
		PeerAddr: "127.0.0.1:9000",
	}
	for _, addr := range []string{"127.0.0.1", "127.0.0.1:65536"} {
		t.Run(addr, func(t *testing.T) {
			msg := valid
			msg.PeerAddr = addr
			id, err := Send(&node.P2PNode{}, msg)
			if id != "" || err == nil || !strings.Contains(err.Error(), "invalid peer address") {
				t.Errorf("Send = (%q, %v), want address parsing error", id, err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		edit func(*commands.TransferSendMsg)
	}{
		{"missing file", func(m *commands.TransferSendMsg) { m.AbsPath = filepath.Join(t.TempDir(), "missing") }},
		{"directory", func(m *commands.TransferSendMsg) { m.AbsPath = t.TempDir() }},
		{"invalid peer ID", func(m *commands.TransferSendMsg) { m.PeerId = "invalid" }},
		{"zero port", func(m *commands.TransferSendMsg) { m.PeerAddr = "127.0.0.1:0" }},
		{"missing host", func(m *commands.TransferSendMsg) { m.PeerAddr = ":9000" }},
		{"unspecified host", func(m *commands.TransferSendMsg) { m.PeerAddr = "0.0.0.0:9000" }},
		{"IPv6", func(m *commands.TransferSendMsg) { m.PeerAddr = "[::1]:9000" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := valid
			tc.edit(&msg)
			id, err := Send(&node.P2PNode{}, msg)
			if id != "" || !errors.Is(err, node.ErrNodeNotStarted) {
				t.Errorf("Send = (%q, %v), want node.ErrNodeNotStarted", id, err)
			}
		})
	}
}
