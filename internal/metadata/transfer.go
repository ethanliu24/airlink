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
