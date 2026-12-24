package metadata

const (
	StorageDirectoryName = "airlink"

	KeyStoreEnvVar       = "AIRLINK_KEY_STORE"
	KeyringService       = "Airlink"
	KeyringAccountPrefix = "identity-"
	PrivateKeyLockName   = "private_key.lock"

	PrivateKeyDocumentName  = "private_key.pem"
	IdentityDocumentName    = "identity.json"
	IdentityDocumentVersion = 1

	TrustedPeersDocumentName    = "trusted_peers.json"
	TrustedPeersDocumentVersion = 1

	SettingsDocumentName    = "settings.json"
	SettingsDocumentVersion = 1

	TransferHistoryDocumentName = "transfer_history.json"
	TransferHistoryVersion      = 1
)
