package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/internal/metadata"
	engineTransfer "airlink/internal/transfer"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

type testSendNode struct {
	send       func(metadata.PeerId, *net.UDPAddr, string) (engineTransfer.TransferId, error)
	submitFile func(engineTransfer.TransferId, string) error
	updateFile func(engineTransfer.TransferId, string) error
	submitPeer func(engineTransfer.TransferId, metadata.PeerId, *net.UDPAddr) error
	cancel     func(engineTransfer.TransferId) error
}

func (n *testSendNode) SendFile(id metadata.PeerId, addr *net.UDPAddr, file string) (engineTransfer.TransferId, error) {
	return n.send(id, addr, file)
}
func (n *testSendNode) SubmitSendFilePath(id engineTransfer.TransferId, path string) error {
	return n.submitFile(id, path)
}
func (n *testSendNode) UpdateSendFilePath(id engineTransfer.TransferId, path string) error {
	return n.updateFile(id, path)
}
func (n *testSendNode) SubmitSendPeer(id engineTransfer.TransferId, peer metadata.PeerId, addr *net.UDPAddr) error {
	return n.submitPeer(id, peer, addr)
}
func (n *testSendNode) CancelSend(id engineTransfer.TransferId) error { return n.cancel(id) }

func TestSendWorkflowSelection(t *testing.T) {
	const id = "engine-transfer"
	const peerID = "12345678-1234-1234-1234-123456789abc"
	const peerAddr = "127.0.0.1:9000"
	path := filepath.Join(t.TempDir(), "file.txt")
	require.NoError(t, os.WriteFile(path, []byte("file"), 0600))
	var submittedFile, updatedFile, selectedPeer string
	failure := errors.New("recipient mismatch")
	model := Model{Node: &testSendNode{
		submitFile: func(got, file string) error { require.Equal(t, id, got); submittedFile = file; return nil },
		updateFile: func(got, file string) error { require.Equal(t, id, got); updatedFile = file; return nil },
		submitPeer: func(got, peer string, addr *net.UDPAddr) error {
			require.Equal(t, id, got)
			require.Equal(t, peerAddr, addr.String())
			if peer != peerID {
				return failure
			}
			selectedPeer = peer
			return nil
		},
	}}
	var page PageState
	fileDone := make(chan struct{})
	result, _ := model.Update(&page, &engineTransfer.RequestSendFilePathPayload{TransferId: id, Done: fileDone})
	require.Equal(t, FocusPage, result.Focus)
	require.Equal(t, id, page.TransferId)
	picker := page.FilePicker
	require.NotNil(t, picker)
	result, _ = model.Update(&page, components.FilePickerSelectedMsg{Picker: picker, Path: path})
	require.NoError(t, result.Err)
	require.Equal(t, path, submittedFile)
	require.Nil(t, page.PeerDiscovery)
	close(fileDone)

	peerDone := make(chan struct{})
	model.Update(&page, &engineTransfer.RequestSendPeerAddrPayload{TransferId: id, FilePath: path, PeerId: peerID, Done: peerDone})
	oldPeerPicker := page.PeerDiscovery
	require.NotNil(t, oldPeerPicker)
	result = model.HandleKey(&page, tea.KeyPressMsg{Code: tea.KeyBackspace})
	require.NotNil(t, result.Command)
	require.Equal(t, id, page.TransferId)
	require.NotNil(t, page.FilePicker)
	model.Update(&page, components.DiscoveredPeerSelectedMsg{Picker: oldPeerPicker, PeerID: peerID, PeerAddr: peerAddr})
	require.Empty(t, selectedPeer)
	second := filepath.Join(filepath.Dir(path), "second.txt")
	model.Update(&page, components.FilePickerSelectedMsg{Picker: page.FilePicker, Path: second})
	require.Equal(t, second, updatedFile)
	require.Equal(t, second, page.SelectedFile)
	require.NotSame(t, oldPeerPicker, page.PeerDiscovery)
	result, _ = model.Update(&page, components.DiscoveredPeerSelectedMsg{Picker: page.PeerDiscovery, PeerID: "different", PeerAddr: peerAddr})
	require.ErrorIs(t, result.Err, failure)
	require.NotNil(t, page.PeerDiscovery)
	result, _ = model.Update(&page, components.DiscoveredPeerSelectedMsg{Picker: page.PeerDiscovery, PeerID: peerID, PeerAddr: peerAddr})
	require.NoError(t, result.Err)
	require.Equal(t, peerID, selectedPeer)
	require.Equal(t, PageState{TransferId: id, SelectedFile: second}, page)
}

func TestSendResultPreservesNewerPrompt(t *testing.T) {
	failure := errors.New("send failed")
	model := Model{Node: &testSendNode{send: func(string, *net.UDPAddr, string) (string, error) { return "", failure }}}
	var page PageState
	result, _ := model.Update(&page, &commands.TransferSendMsg{AbsPath: "/file.txt", PeerId: "peer", PeerAddr: "127.0.0.1:9000"})
	first := result.Command
	model.Update(&page, &engineTransfer.RequestSendFilePathPayload{TransferId: "newer", Done: make(chan struct{})})
	prompt := page
	result, _ = model.Update(&page, first())
	require.ErrorIs(t, result.Err, failure)
	require.Equal(t, KeepFocus, result.Focus)
	require.Equal(t, prompt, page)
}

func TestSendFinishedBeforeInitialResult(t *testing.T) {
	model := Model{Node: &testSendNode{send: func(string, *net.UDPAddr, string) (string, error) { return "finished", nil }}}
	var page PageState
	result, _ := model.Update(&page, &commands.TransferSendMsg{AbsPath: "/file.txt", PeerId: "peer", PeerAddr: "127.0.0.1:9000"})
	cmd := result.Command
	require.NotNil(t, page.Starting)
	model.Update(&page, &engineTransfer.TransferFinishedPayload{TransferId: "finished", Direction: engineTransfer.TransferSend, Outcome: engineTransfer.TransferSucceeded})
	model.Update(&page, &engineTransfer.TransferFinishedPayload{TransferId: "other", Direction: engineTransfer.TransferSend, Outcome: engineTransfer.TransferSucceeded})
	model.Update(&page, cmd())
	require.False(t, page.HasSend(), "a finished transfer must not reopen the cancelable page")
}
