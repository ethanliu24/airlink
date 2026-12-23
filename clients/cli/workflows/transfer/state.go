package transfer

import (
	"airlink/clients/cli/components"
	"airlink/internal/discovery"
	"airlink/internal/metadata"
	engineTransfer "airlink/internal/transfer"
	"net"
)

type SendNode interface {
	SendFile(metadata.PeerId, *net.UDPAddr, string) (engineTransfer.TransferId, error)
	SubmitSendFilePath(engineTransfer.TransferId, string) error
	UpdateSendFilePath(engineTransfer.TransferId, string) error
	SubmitSendPeer(engineTransfer.TransferId, metadata.PeerId, *net.UDPAddr) error
	CancelSend(engineTransfer.TransferId) error
}

type Model struct {
	Node         SendNode
	PeerSnapshot func() []discovery.PeerRecord
}

// sendStart tracks cancellation and completion events received before a fully
// specified command has returned its engine transfer ID.
type sendStart struct {
	canceled bool
	finished []engineTransfer.TransferId
}

type PageState struct {
	TransferId    engineTransfer.TransferId
	Starting      *sendStart
	Missing       MissingSendField
	Done          <-chan struct{}
	SelectedFile  string
	PeerId        metadata.PeerId
	PeerAddr      string
	FilePicker    *components.FilePicker
	PeerDiscovery *components.PeerDiscovery
}

func (page *PageState) HasSend() bool {
	return page.TransferId != "" || page.Starting != nil
}

func promptOpen(done <-chan struct{}) bool {
	select {
	case <-done:
		return false
	default:
		return true
	}
}
