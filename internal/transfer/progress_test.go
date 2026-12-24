package transfer

import (
	"airlink/internal/event"
	"airlink/internal/metadata"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertProgressReports(t *testing.T, reports []event.Event, id metadata.TransferId, direction metadata.TransferDirection, total, processed uint64) {
	t.Helper()
	require.GreaterOrEqual(t, len(reports), 2)

	var previous uint64
	for _, report := range reports {
		require.Equal(t, ProgressReportEvtName, report.Name())
		payload, ok := report.Payload().(*ProgressReportPayload)
		require.True(t, ok)
		assert.Equal(t, id, payload.TransferId)
		assert.Equal(t, direction, payload.Direction)
		assert.Equal(t, total, payload.TotalBytes)
		assert.GreaterOrEqual(t, payload.BytesProcessed, previous)
		previous = payload.BytesProcessed
	}

	assert.Zero(t, reports[0].Payload().(*ProgressReportPayload).BytesProcessed)
	assert.Equal(t, processed, previous)
}

func TestProgressReporter(t *testing.T) {
	t.Parallel()

	t.Run("throttles cumulative updates and allows forced snapshots", func(t *testing.T) {
		t.Parallel()

		var reports []event.Event
		reporter := newProgressReporter("transfer-123", metadata.TransferSend, 100, func(e event.Event) error {
			reports = append(reports, e)
			return nil
		})

		reporter.emit()
		// Set the last attempt within the throttle window without depending on scheduling.
		reporter.lastEmittedAt = time.Now().Add(time.Hour)
		reporter.report(20)
		reporter.report(30)
		require.Len(t, reports, 1)

		reporter.lastEmittedAt = time.Now().Add(-progressInterval)
		reporter.report(10)
		require.Len(t, reports, 2)
		assert.EqualValues(t, 60, reports[1].Payload().(*ProgressReportPayload).BytesProcessed)

		reporter.lastEmittedAt = time.Now().Add(time.Hour)
		reporter.report(50)
		require.Len(t, reports, 2)
		reporter.emit()
		require.Len(t, reports, 3)
		assertProgressReports(t, reports, "transfer-123", metadata.TransferSend, 100, 110)
		assert.EqualValues(t, 60, reports[1].Payload().(*ProgressReportPayload).BytesProcessed)
	})

	t.Run("empty file has initial and final snapshots", func(t *testing.T) {
		t.Parallel()

		var reports []event.Event
		reporter := newProgressReporter("empty", metadata.TransferReceive, 0, func(e event.Event) error {
			reports = append(reports, e)
			return nil
		})
		reporter.emit()
		reporter.emit()

		require.Len(t, reports, 2)
		assertProgressReports(t, reports, "empty", metadata.TransferReceive, 0, 0)
	})

	t.Run("failed emissions preserve progress and are throttled", func(t *testing.T) {
		t.Parallel()

		var attempts []event.Event
		reporter := newProgressReporter("transfer-123", metadata.TransferReceive, 10, func(e event.Event) error {
			attempts = append(attempts, e)
			return errors.New("event delivery failed")
		})

		reporter.emit()
		require.False(t, reporter.lastEmittedAt.IsZero())
		reporter.lastEmittedAt = time.Now().Add(time.Hour)
		reporter.report(3)
		reporter.report(4)
		require.Len(t, attempts, 1)
		reporter.emit()
		assertProgressReports(t, attempts, "transfer-123", metadata.TransferReceive, 10, 7)
	})

	t.Run("missing emitter does not prevent accounting", func(t *testing.T) {
		t.Parallel()

		reporter := newProgressReporter("transfer-123", metadata.TransferSend, 5, nil)
		reporter.emit()
		reporter.report(5)
		reporter.emit()
		assert.EqualValues(t, 5, reporter.bytesProcessed)
	})
}

func TestProgressWriter(t *testing.T) {
	t.Parallel()

	writeErr := errors.New("underlying write failed")
	for _, tc := range []struct {
		name string
		n    int
		err  error
	}{
		{name: "full write", n: 5},
		{name: "short write", n: 2},
		{name: "partial write with error", n: 2, err: writeErr},
		{name: "failed write", err: writeErr},
		{name: "zero byte write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var reports []event.Event
			reporter := newProgressReporter("transfer-123", metadata.TransferSend, 5, func(e event.Event) error {
				reports = append(reports, e)
				return errors.New("progress delivery failed")
			})
			data := []byte("hello")
			writer := newProgressWriter(&mockStream{writeFunc: func(p []byte) (int, error) {
				assert.Equal(t, data, p)
				return tc.n, tc.err
			}}, reporter)

			n, err := writer.Write(data)
			assert.Equal(t, tc.n, n)
			assert.Equal(t, tc.err, err)
			assert.EqualValues(t, tc.n, reporter.bytesProcessed)
			if tc.n == 0 {
				assert.Empty(t, reports)
			} else {
				require.Len(t, reports, 1)
				assert.EqualValues(t, tc.n, reports[0].Payload().(*ProgressReportPayload).BytesProcessed)
			}
		})
	}
}
