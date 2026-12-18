package metadata

import "time"

const EngineName = "airlink"

const EngineVersion = "0.0.1"

const (
	QUICMaxIdleTimeout  = 30 * time.Second
	QUICKeepAlivePeriod = 15 * time.Second

	QUICInitialStreamReceiveWindow     = 1 << 20
	QUICMaxStreamReceiveWindow         = 6 << 20
	QUICInitialConnectionReceiveWindow = 2 << 20
	QUICMaxConnectionReceiveWindow     = 12 << 20

	QUICMaxIncomingStreams = 100
	// Airlink uses bidirectional streams for peer authentication and transfers.
	QUICMaxIncomingUniStreams = -1
)
