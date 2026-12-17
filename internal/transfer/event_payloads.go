package transfer

import "airlink/internal/security"

const moduleEventPrefix = "transfer"

const RequestTransferAcceptanceEvtName = moduleEventPrefix + "." + "requestTransferAcceptance"

type RequestTransferAcceptancePayload struct {
	TransferId TransferId
	Done       <-chan struct{}
}

const RequestDownloadDestinationEvtName = moduleEventPrefix + "." + "requestDownloadDestination"

type RequestDownloadDestinationPayload struct {
	TransferId TransferId
	Done       <-chan struct{}
}

const TransferTimedOutEvtName = moduleEventPrefix + "." + "timedOut"

type TransferTimedOutPayload struct {
	TransferId TransferId
	Message    string
}

const ReceiveDuplicateFileNameEvtName = moduleEventPrefix + "." + "duplicateFileName"

type ReceiveDuplicateFileNamePayload struct {
	TransferId      TransferId
	DestinationPath string
	Done            <-chan struct{}
}

const SendTransferCompletedEvtName = moduleEventPrefix + "." + "SendTransferCompleted"

type SendTransferCompletedPayload struct {
	TransferId TransferId
	Result     TransferResult
}

const ReceiveTransferCompletedEvtName = moduleEventPrefix + "." + "ReceiveTransferCompleted"

type ReceiveTransferCompletedPayload struct {
	TransferId TransferId
	Result     TransferResult
	Peer       *security.PeerIdentity
}
