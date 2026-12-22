package commands

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseTransferSend(t *testing.T) {
	path, err := filepath.Abs("photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	const id = "12345678-1234-1234-1234-123456789abc"
	const addr = "127.0.0.1:9000"

	tests := []struct {
		name  string
		input string
		want  TransferSendMsg
	}{
		{"no arguments", "transfer send", TransferSendMsg{}},
		{"file only", "transfer send photo.jpg", TransferSendMsg{AbsPath: path}},
		{"peer ID only", "transfer send --peer-id=" + id, TransferSendMsg{PeerId: id}},
		{"address only", "transfer send --peer-addr=" + addr, TransferSendMsg{PeerAddr: addr}},
		{"file and peer ID", "transfer send --peer-id=" + id + " photo.jpg", TransferSendMsg{AbsPath: path, PeerId: id}},
		{"file and address", "transfer send --peer-addr=" + addr + " photo.jpg", TransferSendMsg{AbsPath: path, PeerAddr: addr}},
		{"both flags", "transfer send --peer-id=" + id + " --peer-addr=" + addr, TransferSendMsg{PeerId: id, PeerAddr: addr}},
		{"all arguments", "transfer send --peer-id=" + id + " --peer-addr=" + addr + " photo.jpg", TransferSendMsg{AbsPath: path, PeerId: id, PeerAddr: addr}},
		{"separate flag values", "transfer send --peer-addr " + addr + " --peer-id " + id + " photo.jpg", TransferSendMsg{AbsPath: path, PeerId: id, PeerAddr: addr}},
		{"single dash flags", "transfer send -peer-id=" + id + " -peer-addr " + addr, TransferSendMsg{PeerId: id, PeerAddr: addr}},
		{"IPv6 address", "transfer send --peer-addr=[::1]:9000", TransferSendMsg{PeerAddr: "[::1]:9000"}},
		{"empty flag values", "transfer send --peer-id= --peer-addr=", TransferSendMsg{}},
		{"repeated flag", "transfer send --peer-id=first --peer-id=" + id, TransferSendMsg{PeerId: id}},
		{"end of flags", "transfer send --peer-id=" + id + " -- photo.jpg", TransferSendMsg{AbsPath: path, PeerId: id}},
		{"end of flags only", "transfer send --", TransferSendMsg{}},
		{"whitespace", "  transfer\t send  --peer-id=" + id + "\n photo.jpg  ", TransferSendMsg{AbsPath: path, PeerId: id}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertTransferSend(t, tt.input, tt.want)
		})
	}
}

func TestParseTransferSendPaths(t *testing.T) {
	for _, path := range []string{
		"./photo.jpg",
		"nested/../photo.jpg",
		"photo=original.jpg",
		"photo-写真.jpg",
		filepath.Join(t.TempDir(), "photo.jpg"),
		"--photo.jpg",
		"--peer-id=literal",
		"-",
		"--",
	} {
		t.Run(path, func(t *testing.T) {
			want, err := filepath.Abs(path)
			if err != nil {
				t.Fatal(err)
			}
			assertTransferSend(t, "transfer send -- "+path, TransferSendMsg{AbsPath: want})
		})
	}
}

func assertTransferSend(t *testing.T, input string, want TransferSendMsg) {
	t.Helper()
	msg, err := Parse(input)
	if err != nil {
		t.Fatalf("Parse(%q): %v", input, err)
	}
	got, ok := msg.(*TransferSendMsg)
	if !ok || got == nil {
		t.Fatalf("Parse(%q) returned %T (%v), want *TransferSendMsg", input, msg, msg)
	}
	if *got != want {
		t.Errorf("Parse(%q) = %+v, want %+v", input, *got, want)
	}
}

func TestParseTransferSendInvalidArguments(t *testing.T) {
	tests := []struct {
		name string
		args string
		want string
	}{
		{"unknown flag", "--unknown=value", "flag provided but not defined"},
		{"unknown flag without value", "--unknown", "flag provided but not defined"},
		{"misspelled flag", "--peer_id=abc", "flag provided but not defined"},
		{"missing peer ID value", "--peer-id", "flag needs an argument"},
		{"missing address value", "--peer-addr", "flag needs an argument"},
		{"invalid flag syntax", "---peer-id=abc", "bad flag syntax"},
		{"multiple paths", "first.jpg second.jpg", "too many positional arguments"},
		{"multiple paths after delimiter", "-- first.jpg second.jpg", "too many positional arguments"},
		{"multiple paths with flags", "--peer-id=abc first.jpg second.jpg", "too many positional arguments"},
		{"flag after positional", "photo.jpg --peer-id=abc", "too many positional arguments"},
		{"flag after positional with separate value", "photo.jpg --peer-id abc", "too many positional arguments"},
		{"dash-prefixed path without delimiter", "--photo.jpg", "flag provided but not defined"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := "transfer send " + tt.args
			msg, err := Parse(input)
			if msg != nil {
				t.Errorf("Parse(%q) returned a message: %v", input, msg)
			}
			if !errors.Is(err, FlagParseErr) {
				t.Fatalf("Parse(%q) returned %v, want FlagParseErr", input, err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not contain %q", err, tt.want)
			}
		})
	}
}

func TestTransferSendMsgFieldEmpty(t *testing.T) {
	tests := []struct {
		name    string
		msg     *TransferSendMsg
		field   string
		empty   bool
		wantErr bool
	}{
		{"nil message", nil, "AbsPath", true, false},
		{"empty path", &TransferSendMsg{}, "AbsPath", true, false},
		{"empty peer ID", &TransferSendMsg{}, "PeerId", true, false},
		{"empty address", &TransferSendMsg{}, "PeerAddr", true, false},
		{"populated path", &TransferSendMsg{AbsPath: "photo.jpg"}, "AbsPath", false, false},
		{"populated peer ID", &TransferSendMsg{PeerId: "abc"}, "PeerId", false, false},
		{"populated address", &TransferSendMsg{PeerAddr: "127.0.0.1:9000"}, "PeerAddr", false, false},
		{"other field populated", &TransferSendMsg{PeerId: "abc"}, "PeerAddr", true, false},
		{"unknown field", &TransferSendMsg{}, "unknown", false, true},
		{"empty field name", &TransferSendMsg{}, "", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.msg.FieldEmpty(tt.field)
			if (err != nil) != tt.wantErr || got != tt.empty {
				t.Errorf("FieldEmpty(%q) = (%t, %v), want empty=%t, error=%t", tt.field, got, err, tt.empty, tt.wantErr)
			}
		})
	}
}
