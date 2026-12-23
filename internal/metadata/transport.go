package metadata

import (
	"time"

	"github.com/quic-go/quic-go"
)

const MaxHandshakeTimeoutSeconds = 3 * time.Second

const (
	StreamCancelCode     quic.StreamErrorCode      = 1
	ConnectionCancelCode quic.ApplicationErrorCode = 1
)
