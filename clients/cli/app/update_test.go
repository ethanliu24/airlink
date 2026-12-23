package app

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/clients/cli/views/sections"
	"airlink/clients/cli/workflows/transfer"
	"airlink/internal/discovery"
	"airlink/internal/metadata"
	"airlink/internal/node"
	engineTransfer "airlink/internal/transfer"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestInvalidCommandFeedback(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()
	m.Update(tea.PasteMsg{Content: "sned"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil {
		t.Error("invalid command unexpectedly scheduled asynchronous work")
	}

	if got := m.commandSecState.Input.Value(); got != "" {
		t.Errorf("invalid command was not cleared: %q", got)
	}
	if m.focusedSection != commandSection {
		t.Error("command section lost focus")
	}
	if layout, _ := m.composeLayout(); !strings.Contains(layout, "! invalid command: sned") {
		t.Error("command error missing from layout")
	}
	assertCommandLayout(t, m, 4)

	m.Update(tea.PasteMsg{Content: "sne"})
	if got := m.commandSecState.Error; got != "invalid command: sned" {
		t.Errorf("editing changed the error: %q", got)
	}
	assertCommandLayout(t, m, 4)

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.commandSecState.Error; got != "invalid command: sne" {
		t.Errorf("new submission did not replace the error: %q", got)
	}

	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if got := m.commandSecState.Error; got != "" {
		t.Errorf("blank submission did not clear the error: %q", got)
	}
	assertCommandLayout(t, m, 3)
}

func TestEmptyCommandDoesNotShowError(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.Init()
	m.Update(tea.PasteMsg{Content: "   "})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.commandSecState.Error != "" {
		t.Error("blank command produced an error")
	}
}

func TestLongInvalidCommandFitsTerminal(t *testing.T) {
	m := newTestModel(80, 24, false)
	m.Init()
	m.Update(tea.PasteMsg{Content: strings.Repeat("x", 5000)})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	assertCommandLayout(t, m, 4)
	layout, cursor := m.composeLayout()
	if !strings.Contains(layout, "! invalid command:") || cursor == nil || cursor.Position.Y >= m.height-2 {
		t.Fatalf("error or cursor missing from command view: cursor %+v", cursor)
	}
}

func TestTransferCommandSubmission(t *testing.T) {
	path, err := filepath.Abs("photo.jpg")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		input string
		want  commands.TransferSendMsg
	}{
		{"empty transfer", "transfer send", commands.TransferSendMsg{}},
		{"file only", "transfer send photo.jpg", commands.TransferSendMsg{AbsPath: path}},
		{"all arguments", "transfer send --peer-id=abc --peer-addr=127.0.0.1:9000 photo.jpg", commands.TransferSendMsg{AbsPath: path, PeerId: "abc", PeerAddr: "127.0.0.1:9000"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel(80, 24, true)
			m.Init()
			m.Update(tea.PasteMsg{Content: "transfer"})
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.commandSecState.Error == "" {
				t.Fatal("expected an error before the valid submission")
			}

			m.Update(tea.PasteMsg{Content: tt.input})
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd == nil {
				t.Fatal("valid transfer command did not schedule a message")
			}
			msg := cmd()
			got, ok := msg.(*commands.TransferSendMsg)
			if !ok || got == nil || *got != tt.want {
				t.Errorf("command returned %T (%+v), want %+v", msg, msg, tt.want)
			}
			if got := m.commandSecState.Input.Value(); got != "" {
				t.Errorf("command input was not cleared: %q", got)
			}
			if got := m.commandSecState.Error; got != "" {
				t.Errorf("valid command did not clear the previous error: %q", got)
			}
			if m.focusedSection != commandSection {
				t.Error("command section lost focus")
			}
			assertCommandLayout(t, m, 3)
		})
	}
}

func TestTransferCommandFlagErrorFeedback(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"transfer send --unknown", "flag provided but not defined"},
		{"transfer send --peer-id", "flag needs an argument"},
		{"transfer send first.jpg second.jpg", "too many positional arguments"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			m := newTestModel(80, 24, true)
			m.Init()
			m.Update(tea.PasteMsg{Content: tt.input})
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if cmd != nil {
				t.Error("invalid transfer unexpectedly scheduled a message")
			}
			if got := m.commandSecState.Error; !strings.HasPrefix(got, "flag parse error: ") || !strings.Contains(got, tt.want) {
				t.Errorf("command error = %q, want flag parse error containing %q", got, tt.want)
			}
			if got := m.commandSecState.Input.Value(); got != "" {
				t.Errorf("invalid transfer input was not cleared: %q", got)
			}
			if layout, _ := m.composeLayout(); !strings.Contains(layout, "! flag parse error:") {
				t.Error("flag error missing from layout")
			}
			assertCommandLayout(t, m, 4)
		})
	}
}

func TestTransferCommandDispatch(t *testing.T) {
	m := newTestModel(80, 24, true)
	m.transferWorkflow.Node = &node.P2PNode{}
	m.Init()
	path := filepath.Join(t.TempDir(), "photo.jpg")
	if err := os.WriteFile(path, []byte("photo"), 0600); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.PasteMsg{Content: "transfer send --peer-id=12345678-1234-1234-1234-123456789abc --peer-addr=127.0.0.1:9000 " + path})
	_, parseCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if parseCmd == nil {
		t.Fatal("expected command submission to emit a message")
	}
	_, sendCmd := m.Update(parseCmd())
	if sendCmd == nil {
		t.Fatal("expected transfer message to schedule a send")
	}
	result, ok := sendCmd().(transfer.SendResultMsg)
	if !ok || result.ID != "" || !errors.Is(result.Err, node.ErrNodeNotStarted) {
		t.Fatalf("send result = %+v, want node.ErrNodeNotStarted", result)
	}
	require.NotNil(t, m.pageSecState.Transfers.Starting)
	m.Update(result)
	require.False(t, m.pageSecState.Transfers.HasSend())
	require.Equal(t, node.ErrNodeNotStarted.Error(), m.commandSecState.Error)
}

type appTestSendNode struct {
	send       func(metadata.PeerId, *net.UDPAddr, string) (engineTransfer.TransferId, error)
	submitFile func(engineTransfer.TransferId, string) error
	updateFile func(engineTransfer.TransferId, string) error
	submitPeer func(engineTransfer.TransferId, metadata.PeerId, *net.UDPAddr) error
	cancel     func(engineTransfer.TransferId) error
}

func (n *appTestSendNode) SendFile(id metadata.PeerId, addr *net.UDPAddr, file string) (engineTransfer.TransferId, error) {
	return n.send(id, addr, file)
}
func (n *appTestSendNode) SubmitSendFilePath(id engineTransfer.TransferId, path string) error {
	return n.submitFile(id, path)
}
func (n *appTestSendNode) UpdateSendFilePath(id engineTransfer.TransferId, path string) error {
	return n.updateFile(id, path)
}
func (n *appTestSendNode) SubmitSendPeer(id engineTransfer.TransferId, peer metadata.PeerId, addr *net.UDPAddr) error {
	return n.submitPeer(id, peer, addr)
}
func (n *appTestSendNode) CancelSend(id engineTransfer.TransferId) error { return n.cancel(id) }

func TestIncompleteSendRequestsReachEngine(t *testing.T) {
	m := newTestModel(80, 24, true)
	var requests []commands.TransferSendMsg
	m.transferWorkflow.Node = &appTestSendNode{send: func(peer string, addr *net.UDPAddr, file string) (string, error) {
		request := commands.TransferSendMsg{AbsPath: file, PeerId: peer}
		if addr != nil {
			request.PeerAddr = addr.String()
		}
		requests = append(requests, request)
		return "engine-transfer", nil
	}}
	want := []commands.TransferSendMsg{{PeerId: "peer"}, {AbsPath: "/photo.jpg"}}
	for _, request := range want {
		_, cmd := m.Update(&request)
		require.NotNil(t, cmd)
		require.False(t, m.pageSecState.Transfers.HasSend(), "engine must request input before opening a prompt")
		m.Update(cmd())
	}
	require.Equal(t, want, requests)
}

func TestInteractiveSendWorkflow(t *testing.T) {
	const id = "engine-transfer"
	const peerID = "12345678-1234-1234-1234-123456789abc"
	const peerAddr = "127.0.0.1:9000"
	addr := &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9000}
	path := filepath.Join(t.TempDir(), "photo.jpg")
	require.NoError(t, os.WriteFile(path, []byte("photo"), 0600))

	for _, tt := range []struct {
		name    string
		request commands.TransferSendMsg
	}{
		{"all fields missing", commands.TransferSendMsg{}},
		{"file supplied", commands.TransferSendMsg{AbsPath: path}},
		{"recipient supplied", commands.TransferSendMsg{PeerId: peerID, PeerAddr: peerAddr}},
		{"peer ID supplied", commands.TransferSendMsg{AbsPath: path, PeerId: peerID}},
		{"peer address supplied", commands.TransferSendMsg{AbsPath: path, PeerAddr: peerAddr}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestModel(80, 24, true)
			var submittedPath, submittedPeer string
			m.transferWorkflow.Node = &appTestSendNode{
				send: func(peer string, address *net.UDPAddr, file string) (string, error) {
					require.Equal(t, tt.request.PeerId, peer)
					require.Equal(t, tt.request.AbsPath, file)
					if tt.request.PeerAddr == "" {
						require.Nil(t, address)
					} else {
						require.Equal(t, tt.request.PeerAddr, address.String())
					}
					return id, nil
				},
				submitFile: func(got, file string) error { require.Equal(t, id, got); submittedPath = file; return nil },
				submitPeer: func(got, peer string, address *net.UDPAddr) error {
					require.Equal(t, id, got)
					require.Equal(t, peerAddr, address.String())
					submittedPeer = peer
					return nil
				},
			}
			m.transferWorkflow.PeerSnapshot = func() []discovery.PeerRecord {
				return []discovery.PeerRecord{{Peer: discovery.Peer{Id: peerID, Name: "Desktop PC", Address: addr}}}
			}
			_, cmd := m.Update(&tt.request)
			require.NotNil(t, cmd)
			m.Update(cmd())
			require.False(t, m.pageSecState.Transfers.HasSend())
			if tt.request.AbsPath == "" {
				done := make(chan struct{})
				_, load := m.Update(&engineTransfer.RequestSendFilePathPayload{TransferId: id, Done: done})
				require.NotNil(t, load)
				m.Update(load())
				page := m.pageSecState.Transfers
				require.Equal(t, id, page.TransferId)
				require.Equal(t, transfer.MissingFilePath, page.Missing)
				require.Equal(t, sections.TransfersTab, m.pageSecState.ActiveTab)
				require.Contains(t, sections.ViewPage(m.pageSecState, 58, 15), "Choose a file")
				layout, _ := m.composeLayout()
				width, height := lipgloss.Size(layout)
				require.Equal(t, m.width, width)
				require.Equal(t, m.height, height)
				require.Contains(t, layout, "Path:")
				m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
				m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
				m.Update(tea.PasteMsg{Content: path})
				_, openCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				require.NotNil(t, openCmd)
				_, selectedCmd := m.Update(openCmd())
				require.NotNil(t, selectedCmd)
				m.Update(selectedCmd())
				require.Equal(t, path, submittedPath)
				close(done)
			}
			if tt.request.PeerId == "" || tt.request.PeerAddr == "" {
				done := make(chan struct{})
				if tt.request.PeerAddr == "" {
					m.Update(&engineTransfer.RequestSendPeerAddrPayload{TransferId: id, FilePath: path, PeerId: tt.request.PeerId, Done: done})
				} else {
					m.Update(&engineTransfer.RequestSendPeerIdPayload{TransferId: id, FilePath: path, PeerAddr: addr, Done: done})
				}
				require.Contains(t, sections.ViewPage(m.pageSecState, 58, 15), "Choose a recipient")
				layout, _ := m.composeLayout()
				width, height := lipgloss.Size(layout)
				require.Equal(t, m.width, width)
				require.Equal(t, m.height, height)
				require.Contains(t, layout, "Desktop PC")
				_, selectedCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				require.NotNil(t, selectedCmd)
				m.Update(selectedCmd())
				require.Equal(t, peerID, submittedPeer)
				close(done)
			}
			require.Equal(t, transfer.PageState{TransferId: id, SelectedFile: path}, m.pageSecState.Transfers)
		})
	}
}

func TestSendWorkflowReselectsFile(t *testing.T) {
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first.txt"), filepath.Join(dir, "second.txt")
	for _, path := range []string{first, second} {
		require.NoError(t, os.WriteFile(path, []byte("file"), 0600))
	}
	const peerID = "12345678-1234-1234-1234-123456789abc"
	m := newTestModel(80, 24, true)
	var updated string
	m.transferWorkflow.Node = &appTestSendNode{
		updateFile: func(id, path string) error { require.Equal(t, "engine-transfer", id); updated = path; return nil },
		submitPeer: func(string, string, *net.UDPAddr) error { t.Fatal("stale peer selection"); return nil },
	}
	m.transferWorkflow.PeerSnapshot = func() []discovery.PeerRecord {
		return []discovery.PeerRecord{{Peer: discovery.Peer{Id: peerID, Name: "Desktop", Address: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 9000}}}}
	}
	m.Update(&engineTransfer.RequestSendPeerAddrPayload{TransferId: "engine-transfer", FilePath: first, PeerId: peerID, Done: make(chan struct{})})
	page := m.pageSecState.Transfers
	require.NotNil(t, page.PeerDiscovery)
	require.Contains(t, sections.ViewPage(m.pageSecState, 58, 15), "File: first.txt")
	_, backCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	require.NotNil(t, backCmd)
	require.NotNil(t, m.pageSecState.Transfers.FilePicker)
	require.Equal(t, page.TransferId, m.pageSecState.Transfers.TransferId)
	require.Empty(t, updated)
	m.Update(components.DiscoveredPeerSelectedMsg{Picker: page.PeerDiscovery, PeerID: peerID, PeerAddr: "127.0.0.1:9000"})
	m.Update(backCmd())
	require.Contains(t, ansi.Strip(sections.ViewPage(m.pageSecState, 58, 15)), "> first.txt")
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	_, openCmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, openCmd)
	_, selectionCmd := m.Update(openCmd())
	require.NotNil(t, selectionCmd)
	m.Update(selectionCmd())
	result := m.pageSecState.Transfers
	require.Equal(t, second, updated)
	require.Equal(t, second, result.SelectedFile)
	require.Equal(t, page.TransferId, result.TransferId)
	require.NotNil(t, result.PeerDiscovery)
	view := sections.ViewPage(m.pageSecState, 58, 15)
	require.Contains(t, view, "File: second.txt")
	require.NotContains(t, view, "File: first.txt")
}

func TestSendResultsPreserveNewerSelection(t *testing.T) {
	m := newTestModel(80, 24, true)
	failure := errors.New("setup failed")
	m.transferWorkflow.Node = &appTestSendNode{send: func(_ string, _ *net.UDPAddr, file string) (string, error) {
		if file == "/photo.jpg" {
			return "", failure
		}
		return "engine-transfer-2", nil
	}}
	request := commands.TransferSendMsg{AbsPath: "/photo.jpg", PeerId: "peer", PeerAddr: "127.0.0.1:9000"}
	_, first := m.Update(&request)
	request.AbsPath = "/another.jpg"
	_, second := m.Update(&request)
	m.Update(second())
	require.Equal(t, "engine-transfer-2", m.pageSecState.Transfers.TransferId)
	m.Update(first())
	require.Equal(t, failure.Error(), m.commandSecState.Error)
	require.Equal(t, "engine-transfer-2", m.pageSecState.Transfers.TransferId)
	m.Update(&engineTransfer.TransferFinishedPayload{TransferId: "other", Direction: engineTransfer.TransferSend, Outcome: engineTransfer.TransferCanceled})
	require.Equal(t, "engine-transfer-2", m.pageSecState.Transfers.TransferId)
}

var cancelKey = tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl}

func TestCancelFocusedDraft(t *testing.T) {
	for _, event := range []tea.Msg{
		&engineTransfer.RequestSendFilePathPayload{TransferId: "focused", Done: make(chan struct{})},
		&engineTransfer.RequestSendPeerAddrPayload{TransferId: "focused", FilePath: "/photo.jpg", Done: make(chan struct{})},
	} {
		m := newTestModel(80, 24, true)
		var canceled []string
		m.transferWorkflow.Node = &appTestSendNode{cancel: func(id string) error { canceled = append(canceled, id); return nil }}
		m.Update(&engineTransfer.RequestSendFilePathPayload{TransferId: "other", Done: make(chan struct{})})
		m.Update(event)
		page := m.pageSecState.Transfers
		m.Update(cancelKey)
		require.Equal(t, []string{"focused"}, canceled)
		require.False(t, m.pageSecState.Transfers.HasSend())
		require.Equal(t, commandSection, m.focusedSection)
		_, cmd := m.Update(components.FilePickerSelectedMsg{Picker: page.FilePicker, Path: "/photo.jpg"})
		require.Nil(t, cmd)
		_, cmd = m.Update(components.DiscoveredPeerSelectedMsg{Picker: page.PeerDiscovery, PeerID: "peer", PeerAddr: "127.0.0.1:9000"})
		require.Nil(t, cmd)
	}
}

func newCancelTestModel(t *testing.T, stub *appTestSendNode) (*Model, tea.Cmd) {
	t.Helper()
	m := newTestModel(80, 24, true)
	m.transferWorkflow.Node = stub
	request := commands.TransferSendMsg{AbsPath: "/photo.jpg", PeerId: "peer", PeerAddr: "127.0.0.1:9000"}
	_, cmd := m.Update(&request)
	require.NotNil(t, cmd)
	m.pageSecState.ActiveTab = sections.TransfersTab
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	return m, cmd
}

func TestCancelActiveSend(t *testing.T) {
	var canceled string
	m, cmd := newCancelTestModel(t, &appTestSendNode{
		send:   func(string, *net.UDPAddr, string) (string, error) { return "active-transfer", nil },
		cancel: func(id string) error { canceled = id; return nil },
	})
	m.Update(cmd())
	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	m.Update(cancelKey)
	require.Empty(t, canceled)
	m.Update(tea.KeyPressMsg{Code: tea.KeyF3})
	m.Update(cancelKey)
	require.Equal(t, "active-transfer", canceled)
	require.False(t, m.pageSecState.Transfers.HasSend())
	require.Equal(t, commandSection, m.focusedSection)
	m.Update(cancelKey)
	require.NotContains(t, sections.ViewPage(m.pageSecState, 58, 15), "ctrl+x cancel")
}

func TestCancelSendWhileStarting(t *testing.T) {
	var canceled string
	m, cmd := newCancelTestModel(t, &appTestSendNode{
		send:   func(string, *net.UDPAddr, string) (string, error) { return "later-transfer", nil },
		cancel: func(id string) error { canceled = id; return nil },
	})
	m.Update(cancelKey)
	require.False(t, m.pageSecState.Transfers.HasSend())
	require.Empty(t, canceled)
	m.Update(cmd())
	require.Equal(t, "later-transfer", canceled)
}

func TestCancelStartingSendThatFailsSetup(t *testing.T) {
	m, cmd := newCancelTestModel(t, &appTestSendNode{
		send:   func(string, *net.UDPAddr, string) (string, error) { return "", errors.New("setup failed") },
		cancel: func(string) error { t.Fatal("setup failure canceled an unknown transfer"); return nil },
	})
	m.Update(cancelKey)
	m.Update(cmd())
	require.False(t, m.pageSecState.Transfers.HasSend())
	require.Empty(t, m.commandSecState.Error)
}

func TestCancelSendFailureAllowsRetry(t *testing.T) {
	failure := errors.New("cancel failed")
	attempts := 0
	m, cmd := newCancelTestModel(t, &appTestSendNode{
		send: func(string, *net.UDPAddr, string) (string, error) { return "active-transfer", nil },
		cancel: func(id string) error {
			require.Equal(t, "active-transfer", id)
			attempts++
			if attempts == 1 {
				return failure
			}
			return nil
		},
	})
	m.Update(cmd())
	m.Update(cancelKey)
	require.Equal(t, failure.Error(), m.commandSecState.Error)
	require.Equal(t, "active-transfer", m.pageSecState.Transfers.TransferId)
	m.Update(cancelKey)
	require.Equal(t, 2, attempts)
	require.False(t, m.pageSecState.Transfers.HasSend())
}

func TestPeerDiscoveryRefreshesPendingPage(t *testing.T) {
	m := newTestModel(80, 24, true)
	var peers []discovery.PeerRecord
	m.transferWorkflow.PeerSnapshot = func() []discovery.PeerRecord { return peers }
	_, cmd := m.Update(&engineTransfer.RequestSendPeerAddrPayload{TransferId: "first", FilePath: "/photo.jpg", Done: make(chan struct{})})
	picker := m.pageSecState.Transfers.PeerDiscovery
	require.NotNil(t, cmd)
	require.NotNil(t, picker)
	require.Equal(t, pageSection, m.focusedSection)
	require.Contains(t, sections.ViewPage(m.pageSecState, 58, 15), "No matching peers")
	peers = []discovery.PeerRecord{{Peer: discovery.Peer{Id: "peer-id", Name: "MacBook", Address: &net.UDPAddr{IP: net.ParseIP("192.168.1.12"), Port: 2222}}}}
	_, next := m.Update(transfer.PeerDiscoveryRefreshMsg{Picker: picker})
	require.NotNil(t, next)
	require.Contains(t, sections.ViewPage(m.pageSecState, 58, 15), "MacBook")
	m.Update(&engineTransfer.RequestSendPeerAddrPayload{TransferId: "second", FilePath: "/another.jpg", PeerId: "different-peer", Done: make(chan struct{})})
	_, cmd = m.Update(transfer.PeerDiscoveryRefreshMsg{Picker: picker})
	require.Nil(t, cmd)
	require.NotContains(t, sections.ViewPage(m.pageSecState, 58, 15), "MacBook")
	_, cmd = m.Update(components.DiscoveredPeerSelectedMsg{Picker: picker, PeerID: "peer-id", PeerAddr: "192.168.1.12:2222"})
	require.Nil(t, cmd)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, commandSection, m.focusedSection)
}
