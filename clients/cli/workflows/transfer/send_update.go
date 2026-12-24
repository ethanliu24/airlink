package transfer

import (
	"airlink/clients/cli/commands"
	"airlink/clients/cli/components"
	"airlink/internal/metadata"
	engineTransfer "airlink/internal/transfer"
	"fmt"
	"net"
	"slices"

	tea "charm.land/bubbletea/v2"
)

func (c *Model) startSend(page *PageState, request commands.TransferSendMsg) UpdateResult {
	start := &sendStart{}
	// A complete command has no input prompt, but setup may take time.
	if request.AbsPath != "" && request.PeerId != "" && request.PeerAddr != "" && page.Missing == "" {
		*page = PageState{Starting: start, SelectedFile: request.AbsPath}
	}
	n := c.Node
	return UpdateResult{Command: func() tea.Msg {
		id, err := Send(n, request)
		return SendResultMsg{start: start, ID: id, Err: err}
	}}
}

func (c *Model) handleSendResult(page *PageState, msg SendResultMsg) UpdateResult {
	if msg.start != nil && msg.start.canceled {
		if msg.Err == nil && msg.ID != "" {
			return UpdateResult{Err: c.Node.CancelSend(msg.ID)}
		}
		return UpdateResult{}
	}
	if msg.start == nil || page.Starting != msg.start {
		return UpdateResult{Err: msg.Err}
	}
	if msg.Err != nil {
		*page = PageState{}
		return UpdateResult{Err: msg.Err, Focus: FocusCommand}
	}
	if slices.Contains(msg.start.finished, msg.ID) {
		*page = PageState{}
		return UpdateResult{Focus: FocusCommand}
	}
	page.Starting = nil
	page.TransferId = msg.ID
	return UpdateResult{}
}

func (c *Model) showFilePrompt(page *PageState, msg *engineTransfer.RequestSendFilePathPayload) UpdateResult {
	if msg == nil || msg.TransferId == "" || !promptOpen(msg.Done) {
		return UpdateResult{}
	}
	picker := components.NewFilePicker()
	*page = PageState{TransferId: msg.TransferId, Missing: MissingFilePath, Done: msg.Done, FilePicker: picker}
	return UpdateResult{Command: picker.Init(), Focus: FocusPage}
}

func (c *Model) showPeerAddrPrompt(page *PageState, msg *engineTransfer.RequestSendPeerAddrPayload) UpdateResult {
	if msg == nil || msg.TransferId == "" || !promptOpen(msg.Done) {
		return UpdateResult{}
	}
	*page = PageState{TransferId: msg.TransferId, Missing: MissingPeerAddr, Done: msg.Done, SelectedFile: msg.FilePath, PeerId: msg.PeerId}
	return c.showRecipient(page)
}

func (c *Model) showPeerIdPrompt(page *PageState, msg *engineTransfer.RequestSendPeerIdPayload) UpdateResult {
	if msg == nil || msg.TransferId == "" || !promptOpen(msg.Done) {
		return UpdateResult{}
	}
	*page = PageState{TransferId: msg.TransferId, Missing: MissingPeerID, Done: msg.Done, SelectedFile: msg.FilePath}
	if msg.PeerAddr != nil {
		page.PeerAddr = msg.PeerAddr.String()
	}
	return c.showRecipient(page)
}

func (c *Model) showRecipient(page *PageState) UpdateResult {
	page.FilePicker = nil
	page.PeerDiscovery = components.NewPeerDiscovery(page.PeerId, page.PeerAddr)
	return UpdateResult{Command: c.refreshPeerDiscovery(page.PeerDiscovery), Focus: FocusPage}
}

func (c *Model) backToFilePicker(page *PageState) UpdateResult {
	if page.PeerDiscovery == nil || !promptOpen(page.Done) {
		return UpdateResult{}
	}
	picker := components.NewFilePicker()
	page.PeerDiscovery = nil
	page.FilePicker = picker
	return UpdateResult{Command: picker.InitAtFile(page.SelectedFile), Focus: FocusPage}
}

func (c *Model) handleFileSelected(page *PageState, path string) UpdateResult {
	if path == "" || !promptOpen(page.Done) {
		return UpdateResult{}
	}
	if page.Missing != MissingFilePath {
		if err := c.Node.UpdateSendFilePath(page.TransferId, path); err != nil {
			return UpdateResult{Err: err}
		}
		page.SelectedFile = path
		return c.showRecipient(page)
	}
	if err := c.Node.SubmitSendFilePath(page.TransferId, path); err != nil {
		return UpdateResult{Err: err}
	}
	*page = PageState{TransferId: page.TransferId, SelectedFile: path}
	return UpdateResult{}
}

func (c *Model) handlePeerSelected(page *PageState, msg components.DiscoveredPeerSelectedMsg) UpdateResult {
	if !promptOpen(page.Done) {
		return UpdateResult{}
	}
	addr, err := net.ResolveUDPAddr("udp", msg.PeerAddr)
	if err != nil {
		return UpdateResult{Err: fmt.Errorf("invalid peer address: %w", err)}
	}
	if err := c.Node.SubmitSendPeer(page.TransferId, msg.PeerID, addr); err != nil {
		return UpdateResult{Err: err}
	}
	*page = PageState{TransferId: page.TransferId, SelectedFile: page.SelectedFile}
	return UpdateResult{}
}

func handleTransferFinished(page *PageState, msg *engineTransfer.TransferFinishedPayload) UpdateResult {
	if msg == nil || msg.TransferId == "" || msg.Direction != metadata.TransferSend {
		return UpdateResult{}
	}
	result := UpdateResult{}
	if page.Starting != nil {
		page.Starting.finished = append(page.Starting.finished, msg.TransferId)
	}
	if page.TransferId == msg.TransferId {
		*page = PageState{}
		result.Focus = FocusCommand
	}
	if msg.Outcome == metadata.TransferFailed || msg.Outcome == metadata.TransferTimedOut {
		result.Err = fmt.Errorf("send %s", msg.Outcome)
	}
	return result
}
