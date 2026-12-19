package transfer

import (
	"airlink/internal/event"
	"time"
)

const debounceDuration = 100 * time.Millisecond

type progressReporter struct {
	transferId     TransferId
	direction      TransferDirection
	bytesProcessed uint64
	totalBytes     uint64
	lastEmittedAt  time.Time
	reportProgress event.EmitEventFunc
}

func (pr *progressReporter) report(processed uint64) error {
	pr.bytesProcessed = min(pr.bytesProcessed + processed, pr.totalBytes)

	if pr.bytesProcessed != pr.totalBytes && time.Since(pr.lastEmittedAt) < debounceDuration {
		return nil
	}

	payload := &ProgressReportPayload{
		TransferId: pr.transferId,
		Direction: pr.direction,
		BytesProcessed: pr.bytesProcessed,
		TotalBytes: pr.totalBytes,
	}

	event, err := event.NewEvent(ProgressReportEvtName, payload)
	if err != nil {
		return err
	}

	if err := pr.reportProgress(event); err != nil {
		return err
	}

	pr.lastEmittedAt = time.Now().UTC()
	return nil
}

func newProgressReporter(
	transferId TransferId,
	direction TransferDirection,
	totalBytes uint64,
	reportProgress event.EmitEventFunc,
) *progressReporter {
	return &progressReporter{
		transferId: transferId,
		direction: direction,
		bytesProcessed: 0,
		totalBytes: totalBytes,
		reportProgress: reportProgress,
	}
}
