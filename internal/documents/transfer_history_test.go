package documents

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"airlink/internal/metadata"

	"github.com/stretchr/testify/require"
)

func TestTransferHistoryDocumentRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	historyPath := filepath.Join(dir, metadata.TransferHistoryDocumentName)
	settingsPath := filepath.Join(dir, metadata.SettingsDocumentName)
	settings, err := OpenSettingsDocument(dir)
	require.NoError(t, err)
	_, err = settings.Read()
	require.NoError(t, err)
	originalSettings, err := os.ReadFile(settingsPath)
	require.NoError(t, err)

	history, err := OpenTransferHistoryDocument(dir)
	require.NoError(t, err)
	require.NoFileExists(t, historyPath)
	empty, err := history.Read()
	require.NoError(t, err)
	require.NotNil(t, empty.Entries)
	require.Empty(t, empty.Entries)
	require.FileExists(t, historyPath)

	startedAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	finishedAt := startedAt.Add(time.Second)
	zeroBytes := uint64(0)
	want := &TransferHistoryDocument{Entries: []TransferHistoryEntry{
		{
			TransferId:      "receive-empty",
			Direction:       metadata.TransferReceive,
			Outcome:         metadata.TransferSucceeded,
			Code:            metadata.TransferSucceededCode,
			WarningCode:     metadata.TrustSaveFailedWarningCode,
			Filename:        "empty.txt",
			SizeBytes:       &zeroBytes,
			PeerId:          "peer-1",
			PeerName:        "Laptop",
			DestinationPath: filepath.Join(dir, "empty.txt"),
			StartedAt:       startedAt,
			FinishedAt:      &finishedAt,
		},
		{
			TransferId: "send-canceled",
			Direction:  metadata.TransferSend,
			Outcome:    metadata.TransferCanceled,
			Code:       metadata.TransferCanceledCode,
			StartedAt:  startedAt,
			FinishedAt: &finishedAt,
		},
	}}
	require.NoError(t, history.Write(want))

	reopened, err := OpenTransferHistoryDocument(dir)
	require.NoError(t, err)
	got, err := reopened.Read()
	require.NoError(t, err)
	require.Equal(t, want, got)

	storedSettings, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	require.Equal(t, originalSettings, storedSettings)
}
