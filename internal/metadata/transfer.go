package metadata

import "time"

const TransferProtocolVersion = uint32(1)

const (
	TransferAcceptTimeout      = 5 * time.Minute
	TransferReceiptTimeout     = 5 * time.Minute
	TransferSendBufferBytes    = 64 * 1024
	TransferReceiveBufferBytes = 64 * 1024
)

type TransferId = string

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

type TransferCode string

const (
	TransferSucceededCode TransferCode = "transfer_succeeded"
	TransferDeclinedCode  TransferCode = "transfer_declined"
	TransferCanceledCode  TransferCode = "transfer_canceled"
	TransferTimedOutCode  TransferCode = "transfer_timed_out"
	TransferFailedCode    TransferCode = "transfer_failed"
)

type TransferWarningCode string

const TrustSaveFailedWarningCode TransferWarningCode = "trust_save_failed"
