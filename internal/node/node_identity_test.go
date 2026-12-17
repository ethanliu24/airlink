package node

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDisplayNameFromHostname(t *testing.T) {
	for _, tt := range []struct {
		hostname string
		want     string
	}{
		{"laptop", "laptop"},
		{"laptop.", "laptop"},
		{"laptop.local", "laptop"},
		{"laptop.local.", "laptop"},
		{"laptop.local.example.", "laptop.local.example"},
	} {
		t.Run(tt.hostname, func(t *testing.T) {
			got, err := displayNameFromHostname(tt.hostname)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestDisplayNameFromHostnameRejectsEmptyName(t *testing.T) {
	for _, hostname := range []string{"", "  ", ".", ".local", ".local."} {
		name, err := displayNameFromHostname(hostname)
		require.Error(t, err, "hostname %q", hostname)
		require.Empty(t, name)
	}
}
