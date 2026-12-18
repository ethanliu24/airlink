package node

import (
	"airlink/internal/documents"
	"airlink/internal/storage"
)

func (n *P2PNode) GetSettings() (*documents.SettingsDocument, error) {
	return n.settingsDocument.Read()
}

// UpdateSettings runs update while holding the settings document lock.
func (n *P2PNode) UpdateSettings(update storage.DocumentUpdateFunc[documents.SettingsDocument]) error {
	return n.settingsDocument.Update(update)
}
