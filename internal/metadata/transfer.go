package metadata

import "time"

const TransferRequestVersion = uint32(1)

const TransferResponseVersion = uint32(1)

const (
	TransferAcceptTimeout      = 5 * time.Minute
	TransferSendBufferBytes    = 64 * 1024
	TransferReceiveBufferBytes = 64 * 1024
)
