package metadata

const (
	MDNSServiceName              = "_airlink._udp"
	MDNSDomainName               = "local."
	MDNSPeerIDTXTKey             = "airlink-id"
	MDNSProtocolVersionTXTKey    = "airlink-mdns-version"
	MDNSPeerNameTXTKey           = "airlink-name"
	MDNSProtocolVersion          = uint32(1)
	MDNSInstancePrefix           = "Airlink-"
	MDNSEntriesDefaultBufferSize = 64
)
