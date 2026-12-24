package main

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/metadata"
	"airlink/internal/node"
	"airlink/internal/transfer"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

func TestDefaultNodeOptions(t *testing.T) {
	var output bytes.Buffer
	options, err := defaultNodeOptions(&output)
	if err != nil {
		t.Fatal(err)
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(configDir, metadata.StorageDirectoryName); options.ProfileDir != want {
		t.Errorf("profile dir = %q, want %q", options.ProfileDir, want)
	}
	if options.KeyStore != documents.DefaultKeyStore() {
		t.Errorf("key store = %q, want platform default", options.KeyStore)
	}
	if options.IP != "" || options.Port != 0 {
		t.Errorf("expected wildcard IP and dynamic port, got %q:%d", options.IP, options.Port)
	}
	if options.Logger == nil {
		t.Fatal("logger is nil")
	}
	options.Logger.Debug("debug detail")
	options.Logger.Info("node ready")
	if got := output.String(); !strings.Contains(got, "level=INFO") || !strings.Contains(got, "node ready") || strings.Contains(got, "debug detail") {
		t.Errorf("unexpected log output: %q", got)
	}
}

func TestDefaultNodeOptionsWithoutLogOutput(t *testing.T) {
	options, err := defaultNodeOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if options.Logger == nil {
		t.Fatal("logger is nil")
	}
	options.Logger.Info("discarded")
}

func TestDefaultNodeOptionsWithoutConfigDirectory(t *testing.T) {
	switch runtime.GOOS {
	case "windows":
		t.Setenv("AppData", "")
	case "plan9":
		t.Setenv("home", "")
	default:
		t.Setenv("HOME", "")
		t.Setenv("XDG_CONFIG_HOME", "")
	}
	_, err := defaultNodeOptions(nil)
	if err == nil || !strings.Contains(err.Error(), "resolve user config directory") {
		t.Fatalf("expected config directory error, got %v", err)
	}
}

func TestInitNode(t *testing.T) {
	options, err := defaultNodeOptions(nil)
	if err != nil {
		t.Fatal(err)
	}
	options.ProfileDir = t.TempDir()
	options.KeyStore = documents.KeyStoreFile
	options.IP = "127.0.0.1"
	n, err := initNode(options)
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("loopback UDP unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Cleanup)
	if n.NodeID() == "" || n.LocalAddr().Port == 0 {
		t.Fatal("expected an initialized node with a bound port")
	}
	if _, err := n.SendFile("", nil, ""); !errors.Is(err, node.ErrNodeNotStarted) {
		t.Errorf("expected node to require explicit startup, got %v", err)
	}
}

func TestInitNodeInvalidAddress(t *testing.T) {
	options := node.NodeOptions{IP: "127.0.0.1", Port: -1, ProfileDir: t.TempDir(), KeyStore: documents.KeyStoreFile}
	n, err := initNode(options)
	if n != nil || err == nil || !strings.Contains(err.Error(), "resolve local UDP address") {
		t.Fatalf("expected invalid address error, got node %v, error %v", n, err)
	}
}

func TestNodeEventHandlerForwardsSendEvents(t *testing.T) {
	var messages []tea.Msg
	handle := nodeEventHandler(func(msg tea.Msg) { messages = append(messages, msg) })
	for _, tc := range []struct {
		name    string
		payload any
	}{
		{transfer.RequestSendFilePathEvtName, &transfer.RequestSendFilePathPayload{TransferId: "send"}},
		{transfer.RequestSendPeerAddrEvtName, &transfer.RequestSendPeerAddrPayload{TransferId: "send"}},
		{transfer.RequestSendPeerIdEvtName, &transfer.RequestSendPeerIdPayload{TransferId: "send"}},
		{transfer.TransferFinishedEvtName, &transfer.TransferFinishedPayload{TransferId: "send", Direction: metadata.TransferSend}},
	} {
		e, err := event.NewEvent(tc.name, tc.payload)
		require.NoError(t, err)
		require.NoError(t, handle(e))
		require.Equal(t, tc.payload, messages[len(messages)-1])
	}
	e, err := event.NewEvent(transfer.TransferFinishedEvtName, &transfer.TransferFinishedPayload{Direction: metadata.TransferReceive})
	require.NoError(t, err)
	require.NoError(t, handle(e))
	e, err = event.NewEvent(transfer.ProgressReportEvtName, &transfer.ProgressReportPayload{})
	require.NoError(t, err)
	require.NoError(t, handle(e))
	require.Len(t, messages, 4)
}
