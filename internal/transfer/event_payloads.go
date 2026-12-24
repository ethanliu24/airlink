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
	Direction  TransferDirection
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

type TransferDirection string

const (
	TransferSend    TransferDirection = "send"
	TransferReceive TransferDirection = "receive"
)

type TransferOutcome string

const (
	TransferSucceeded TransferOutcome = "succeeded"
	TransferDeclined  TransferOutcome = "declined"
	TransferCanceled  TransferOutcome = "canceled"
	TransferTimedOut  TransferOutcome = "timed_out"
	TransferFailed    TransferOutcome = "failed"
)

const TrustSaveFailedWarningCode = "trust_save_failed"

type TransferFinishedPayload struct {
	TransferId  metadata.TransferId
	Direction   TransferDirection
	Outcome     TransferOutcome
	Code        string
	WarningCode string
}

const SendTransferCompletedEvtName = moduleEventPrefix + "." + "sendTransferCompleted"

type SendTransferCompletedPayload struct {
	TransferId metadata.TransferId
	Result     TransferResult
	Outcome    TransferOutcome
	Code       string
}

const ReceiveTransferCompletedEvtName = moduleEventPrefix + "." + "receiveTransferCompleted"

type ReceiveTransferCompletedPayload struct {
	TransferId metadata.TransferId
	Result     TransferResult
	Peer       *security.PeerIdentity
	Outcome    TransferOutcome
	Code       string
}

const ProgressReportEvtName = moduleEventPrefix + "." + "progressReport"

type ProgressReportPayload struct {
	TransferId     metadata.TransferId
	Direction      TransferDirection
	BytesProcessed uint64
	TotalBytes     uint64
}
