package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/internal/node"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSendRequiresCompleteArguments(t *testing.T) {
	const peerID = "12345678-1234-1234-1234-123456789abc"
	const peerAddr = "127.0.0.1:9000"
	path := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(path, []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		msg  commands.TransferSendMsg
		want MissingSendField
	}{
		{"empty", commands.TransferSendMsg{}, MissingFilePath},
		{"file only", commands.TransferSendMsg{AbsPath: path}, MissingPeerID},
		{"peer ID only", commands.TransferSendMsg{PeerId: peerID}, MissingFilePath},
		{"address only", commands.TransferSendMsg{PeerAddr: peerAddr}, MissingFilePath},
		{"file and peer ID", commands.TransferSendMsg{AbsPath: path, PeerId: peerID}, MissingPeerAddr},
		{"file and address", commands.TransferSendMsg{AbsPath: path, PeerAddr: peerAddr}, MissingPeerID},
		{"peer ID and address", commands.TransferSendMsg{PeerId: peerID, PeerAddr: peerAddr}, MissingFilePath},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := Send(&node.P2PNode{}, tt.msg)
			var missing MissingSendField
			if id != "" || !errors.As(err, &missing) || missing != tt.want {
				t.Errorf("Send = (%q, %v), want empty ID and %q", id, err, tt.want)
			}
		})
	}
}

func TestSendValidatesArguments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(path, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}

	valid := commands.TransferSendMsg{
		AbsPath:  path,
		PeerId:   "12345678-1234-1234-1234-123456789abc",
		PeerAddr: "127.0.0.1:9000",
	}

	tests := []struct {
		name string
		edit func(*commands.TransferSendMsg)
		want string
	}{
		{"missing file", func(m *commands.TransferSendMsg) { m.AbsPath = filepath.Join(dir, "missing") }, "stat source file"},
		{"directory", func(m *commands.TransferSendMsg) { m.AbsPath = dir }, "not a regular file"},
		{"invalid peer ID", func(m *commands.TransferSendMsg) { m.PeerId = "invalid" }, "invalid peer ID"},
		{"missing port", func(m *commands.TransferSendMsg) { m.PeerAddr = "127.0.0.1" }, "invalid peer address"},
		{"invalid port", func(m *commands.TransferSendMsg) { m.PeerAddr = "127.0.0.1:65536" }, "invalid peer address"},
		{"zero port", func(m *commands.TransferSendMsg) { m.PeerAddr = "127.0.0.1:0" }, "nonzero port"},
		{"missing host", func(m *commands.TransferSendMsg) { m.PeerAddr = ":9000" }, "specify a host"},
		{"unspecified host", func(m *commands.TransferSendMsg) { m.PeerAddr = "0.0.0.0:9000" }, "specify a host"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msg := valid
			tt.edit(&msg)
			id, err := Send(&node.P2PNode{}, msg)
			if id != "" || err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Send = (%q, %v), want empty ID and %q", id, err, tt.want)
			}
		})
	}

	for _, addr := range []string{"127.0.0.1:9000", "[::1]:9000"} {
		t.Run(addr, func(t *testing.T) {
			msg := valid
			msg.PeerAddr = addr
			id, err := Send(&node.P2PNode{}, msg)
			if id != "" || !errors.Is(err, node.ErrNodeNotStarted) {
				t.Errorf("Send = (%q, %v), want node.ErrNodeNotStarted", id, err)
			}
		})
	}
}
