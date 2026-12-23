package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestUpdateMessageRouting(t *testing.T) {
	var model Model
	var page PageState

	for _, msg := range []tea.Msg{tea.WindowSizeMsg{}, tea.PasteMsg{Content: "input"}} {
		if result, handled := model.Update(&page, msg); handled || result.Command != nil || result.Focus != KeepFocus || result.Err != nil {
			t.Errorf("unrelated message %T: result %+v, handled %v", msg, result, handled)
		}
	}

	for _, msg := range []tea.Msg{
		(*commands.TransferSendMsg)(nil),
		FileSelectedMsg{WorkflowId: "stale", Path: "/file.txt"},
		PeerSelectedMsg{WorkflowId: "stale", PeerID: "peer", PeerAddr: "127.0.0.1:9000"},
		components.FilePickerLoadedMsg{},
		components.FilePickerSelectedMsg{Picker: components.NewFilePicker(), Path: "/file.txt"},
		components.DiscoveredPeerSelectedMsg{Picker: components.NewPeerDiscovery("", ""), PeerID: "peer", PeerAddr: "127.0.0.1:9000"},
		PeerDiscoveryRefreshMsg{Picker: components.NewPeerDiscovery("", "")},
		SendResultMsg{WorkflowId: "stale", ID: "transfer"},
		SendCancelResultMsg{WorkflowId: "stale"},
	} {
		if result, handled := model.Update(&page, msg); !handled || result.Command != nil || result.Focus != KeepFocus || result.Err != nil {
			t.Errorf("stale message %T: result %+v, handled %v", msg, result, handled)
		}
	}
	if len(model.Workflows) != 0 || page != (PageState{}) {
		t.Fatal("unrelated or stale messages changed workflow state")
	}
}

func TestHandleKeyPreservesFilePickerFocus(t *testing.T) {
	var model Model
	var page PageState
	result, handled := model.Update(&page, &commands.TransferSendMsg{})
	if !handled || result.Command == nil || result.Focus != FocusPage || page.FilePicker == nil {
		t.Fatal("expected the file picker")
	}
	if _, handled := model.Update(&page, result.Command()); !handled {
		t.Fatal("file picker load message was not handled")
	}
	if result := model.HandleKey(&page, tea.KeyPressMsg{Code: tea.KeyTab}); result.Focus != KeepFocus || !page.FilePicker.EditingPath() {
		t.Fatal("tab should focus the file path")
	}
	if result := model.HandleKey(&page, tea.KeyPressMsg{Code: tea.KeyEscape}); result.Focus != KeepFocus || page.FilePicker.EditingPath() {
		t.Fatal("escape should first close path editing")
	}
	if result := model.HandleKey(&page, tea.KeyPressMsg{Code: tea.KeyEscape}); result.Focus != FocusCommand {
		t.Fatal("escape outside path editing should return focus to the command")
	}
	model.HandleKey(&page, tea.KeyPressMsg{Code: tea.KeyTab})
	page.Blur()
	if page.FilePicker.EditingPath() {
		t.Fatal("blur did not close path editing")
	}
}
