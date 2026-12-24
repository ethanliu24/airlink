package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/internal/metadata"
	engineTransfer "airlink/internal/transfer"
	"errors"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCancelFocusedTransfer(t *testing.T) {
	var canceled metadata.TransferId
	model := Model{Node: &testSendNode{cancel: func(id string) error { canceled = id; return nil }}}
	var page PageState
	model.Update(&page, &engineTransfer.RequestSendFilePathPayload{TransferId: "pending", Done: make(chan struct{})})
	result := model.CancelFocused(&page)
	require.Equal(t, "pending", canceled)
	require.Equal(t, FocusCommand, result.Focus)
	require.Equal(t, PageState{}, page)
	require.Equal(t, KeepFocus, model.CancelFocused(&page).Focus)
}

func TestCancelStartingSend(t *testing.T) {
	for _, failure := range []error{nil, errors.New("setup failed")} {
		var canceled string
		model := Model{Node: &testSendNode{
			send:   func(string, *net.UDPAddr, string) (string, error) { return "engine-transfer", failure },
			cancel: func(id string) error { canceled = id; return nil },
		}}
		var page PageState
		request := commands.TransferSendMsg{AbsPath: "/file.txt", PeerId: "peer", PeerAddr: "127.0.0.1:9000"}
		result, _ := model.Update(&page, &request)
		cmd := result.Command
		require.NotNil(t, page.Starting)
		require.Equal(t, FocusCommand, model.CancelFocused(&page).Focus)
		require.Equal(t, PageState{}, page)
		require.Empty(t, canceled)
		model.Update(&page, &engineTransfer.RequestSendFilePathPayload{TransferId: "newer", Done: make(chan struct{})})
		newer := page
		result, _ = model.Update(&page, cmd())
		require.NoError(t, result.Err)
		require.Equal(t, newer, page)
		if failure == nil {
			require.Equal(t, "engine-transfer", canceled)
		} else {
			require.Empty(t, canceled)
		}
	}
}

func TestCancelFailureAllowsRetry(t *testing.T) {
	failure := errors.New("cancel failed")
	model := Model{Node: &testSendNode{cancel: func(string) error { return failure }}}
	page := PageState{TransferId: "active", SelectedFile: "/file.txt"}
	before := page
	result := model.CancelFocused(&page)
	require.ErrorIs(t, result.Err, failure)
	require.Equal(t, before, page)
	model.Node = &testSendNode{cancel: func(id string) error { require.Equal(t, "active", id); return nil }}
	require.Equal(t, FocusCommand, model.CancelFocused(&page).Focus)
	require.Equal(t, PageState{}, page)
}
