package node

import (
	"airlink/internal/metadata"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
)

func generateNodeId() (metadata.PeerId, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", err
	}

	return metadata.PeerId(id.String()), nil
}

func (n *P2PNode) NodeID() NodeId {
	return n.nodeId
}

func defaultDisplayName() (string, error) {
	hostname, err := os.Hostname()
	if err != nil {
		return "", fmt.Errorf("get hostname: %w", err)
	}
	return displayNameFromHostname(hostname)
}

func displayNameFromHostname(hostname string) (string, error) {
	displayName := strings.TrimSuffix(hostname, ".")
	displayName = strings.TrimSuffix(displayName, ".local")
	if strings.TrimSpace(displayName) == "" {
		return "", fmt.Errorf("empty hostname for display name")
	}

	return displayName, nil
}
