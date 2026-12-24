package transfer

import (
	"airlink/internal/event"
	"airlink/internal/metadata"
	"io"
	"time"
)

const progressInterval = 100 * time.Millisecond

type progressReporter struct {
	transferId     metadata.TransferId
	direction      metadata.TransferDirection
	bytesProcessed uint64
	totalBytes     uint64
	lastEmittedAt  time.Time
	emitAppEvent   event.EmitEventFunc
}

func (pr *progressReporter) report(processed uint64) {
	pr.bytesProcessed += processed

	if time.Since(pr.lastEmittedAt) < progressInterval {
		return
	}

	pr.emit()
}

func (pr *progressReporter) emit() {
	pr.lastEmittedAt = time.Now()
	if pr.emitAppEvent == nil {
		return
	}

	payload := &ProgressReportPayload{
		TransferId:     pr.transferId,
		Direction:      pr.direction,
		BytesProcessed: pr.bytesProcessed,
		TotalBytes:     pr.totalBytes,
	}

	event, err := event.NewEvent(ProgressReportEvtName, payload)
	if err != nil {
		return
	}

	// Progress updates must not interrupt the transfer.
	_ = pr.emitAppEvent(event)
}

func newProgressReporter(
	transferId metadata.TransferId,
	direction metadata.TransferDirection,
	totalBytes uint64,
	emitAppEvent event.EmitEventFunc,
) *progressReporter {
	return &progressReporter{
		transferId:   transferId,
		direction:    direction,
		totalBytes:   totalBytes,
		emitAppEvent: emitAppEvent,
	}
}

type progressWriter struct {
	writer   io.Writer
	reporter *progressReporter
}

func (pw *progressWriter) Write(b []byte) (int, error) {
	n, err := pw.writer.Write(b)

	if n > 0 {
		pw.reporter.report(uint64(n))
	}

	return n, err
}

func newProgressWriter(writer io.Writer, reporter *progressReporter) *progressWriter {
	return &progressWriter{
		writer:   writer,
		reporter: reporter,
	}
}
