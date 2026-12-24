package transfer

import (
	"airlink/internal/metadata"
	"airlink/internal/security"
	"net"
)

const moduleEventPrefix = "transfer"

const TransferStatusChangedEvtName = moduleEventPrefix + "." + "statusChanged"

type TransferStatusChangedPayload struct {
	TransferId metadata.TransferId
	Direction  metadata.TransferDirection
	Status     TransferStatus
}

const RequestSendFilePathEvtName = moduleEventPrefix + "." + "requestSendFilePath"

type RequestSendFilePathPayload struct {
	TransferId metadata.TransferId
	Done       <-chan struct{}
}

const RequestSendPeerAddrEvtName = moduleEventPrefix + "." + "requestSendPeerAddr"

type RequestSendPeerAddrPayload struct {
	TransferId metadata.TransferId
	FilePath   string
	PeerId     metadata.PeerId
	Done       <-chan struct{}
}

const RequestSendPeerIdEvtName = moduleEventPrefix + "." + "requestSendPeerId"

type RequestSendPeerIdPayload struct {
	TransferId metadata.TransferId
	FilePath   string
	PeerAddr   *net.UDPAddr
	Done       <-chan struct{}
}

const RequestTransferAcceptanceEvtName = moduleEventPrefix + "." + "requestTransferAcceptance"

type RequestTransferAcceptancePayload struct {
	TransferId metadata.TransferId
	Filename   string
	FileSize   uint64
	Mime       string
	SenderName string
	Done       <-chan struct{}
}

const RequestDownloadDestinationEvtName = moduleEventPrefix + "." + "requestDownloadDestination"

type RequestDownloadDestinationPayload struct {
	TransferId metadata.TransferId
	Done       <-chan struct{}
}

const TransferTimedOutEvtName = moduleEventPrefix + "." + "timedOut"

type TransferTimedOutPayload struct {
	TransferId metadata.TransferId
	Message    string
}

const ReceiveDuplicateFileNameEvtName = moduleEventPrefix + "." + "duplicateFileName"

type ReceiveDuplicateFileNamePayload struct {
	TransferId      metadata.TransferId
	DestinationPath string
	Done            <-chan struct{}
}

const TransferFinishedEvtName = moduleEventPrefix + "." + "finished"

type TransferFinishedPayload struct {
	TransferId  metadata.TransferId
	Direction   metadata.TransferDirection
	Outcome     metadata.TransferOutcome
	Code        metadata.TransferCode
	WarningCode metadata.TransferWarningCode
}

const SendTransferCompletedEvtName = moduleEventPrefix + "." + "sendTransferCompleted"

type SendTransferCompletedPayload struct {
	TransferId metadata.TransferId
	Result     TransferResult
	Outcome    metadata.TransferOutcome
	Code       metadata.TransferCode
}

const ReceiveTransferCompletedEvtName = moduleEventPrefix + "." + "receiveTransferCompleted"

type ReceiveTransferCompletedPayload struct {
	TransferId metadata.TransferId
	Result     TransferResult
	Peer       *security.PeerIdentity
	Outcome    metadata.TransferOutcome
	Code       metadata.TransferCode
}

const ProgressReportEvtName = moduleEventPrefix + "." + "progressReport"

type ProgressReportPayload struct {
	TransferId     metadata.TransferId
	Direction      metadata.TransferDirection
	BytesProcessed uint64
	TotalBytes     uint64
}
