package transfer

import (
	"airlink/internal/event"
	"io"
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
	pr.bytesProcessed = min(pr.bytesProcessed+processed, pr.totalBytes)

	if pr.bytesProcessed != pr.totalBytes && time.Since(pr.lastEmittedAt) < debounceDuration {
		return nil
	}

	payload := &ProgressReportPayload{
		TransferId:     pr.transferId,
		Direction:      pr.direction,
		BytesProcessed: pr.bytesProcessed,
		TotalBytes:     pr.totalBytes,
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
		transferId:     transferId,
		direction:      direction,
		bytesProcessed: 0,
		totalBytes:     totalBytes,
		reportProgress: reportProgress,
	}
}

type progressWriter struct {
	writer   io.Writer
	reporter *progressReporter
}

func (pw *progressWriter) Write(b []byte) (int, error) {
	n, err := pw.writer.Write(b)

	if n > 0 {
		if err := pw.reporter.report(uint64(n)); err != nil {
			return n, err
		}
	}

	return n, err
}

func newProgressWriter(writer io.Writer, reporter *progressReporter) *progressWriter {
	return &progressWriter{
		writer: writer,
		reporter: reporter,
	}
}
