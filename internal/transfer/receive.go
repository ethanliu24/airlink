package transfer

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer/models"
	"airlink/internal/wire"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type receiveState string

const (
	receiveInit              receiveState = "init"
	receiveIngestingRequest  receiveState = "ingestingRequest"
	receiveProcessingRequest receiveState = "processingRequest"
	receiveRespond           receiveState = "respond"
	receiveReceiving         receiveState = "receiving"
	receiveSendingReceipt    receiveState = "sendingReceipt"
	receiveDone              receiveState = "done"
	receiveError             receiveState = "error"
)

type receive struct {
	id        metadata.TransferId
	setIdOnce sync.Once

	state    receiveState
	request  *models.TransferRequest
	response *models.TransferResponse
	decision TransferAcceptDecision

	openWriter      file.OpenWriterFunc
	stream          TransferStream
	ctx             context.Context
	cancel          context.CancelFunc
	streamAbortOnce sync.Once

	approvalWaitTimeoutDur time.Duration
	requireAcceptance      bool
	downloadToDefaultPath  bool
	defaultDownloadPath    string
	destinationPath        string
	dupFileAction          file.WriterCommitMode
	consumed               bool

	emitAppEvent             event.EmitEventFunc
	updateStatus             updateTransferStatusFunc
	acceptTransferDecision   chan TransferAcceptDecision
	acceptOnce               sync.Once
	selectedDestination      chan string
	requestDestinationOnce   sync.Once
	handleDupDestination     chan file.WriterCommitMode
	handleDupDestinationOnce sync.Once
}

type ReceiveResult struct {
	Request         *models.TransferRequest
	Response        *models.TransferResponse
	AcceptDecision  TransferAcceptDecision
	DestinationPath string // abs path
	Err             error
}

func (s *ReceiveResult) isTransferResult() {}

func (r *receive) getId() metadata.TransferId {
	return r.id
}

func (r *receive) setId(id metadata.TransferId) {
	r.setIdOnce.Do(func() { r.id = id })
}

func (r *receive) abortStream() {
	r.streamAbortOnce.Do(func() {
		r.stream.Abort()
	})
}

func (r *receive) run() TransferResult {
	var receiveErr error

	if r.getId() == "" {
		receiveErr = fmt.Errorf("transfer receive cannot start, id not set - call setId(id) to set")
		r.state = receiveError
	} else if r.consumed {
		receiveErr = fmt.Errorf("<run> already called on a receive")
		r.state = receiveError
	}

	if !r.consumed {
		r.consumed = true
		abortDone := make(chan struct{})
		stopAbort := context.AfterFunc(r.ctx, func() {
			defer close(abortDone)

			r.abortStream()
		})

		defer func() {
			if r.ctx.Err() != nil || !stopAbort() {
				<-abortDone
			}

			_ = r.stream.Close()
		}()
	}

outer:
	for {
		switch r.state {
		case receiveInit:
			r.state = receiveIngestingRequest
		case receiveIngestingRequest:
			err := r.ingestRequst()
			if err != nil {
				receiveErr = err
				r.state = receiveError
				continue outer
			}

			r.state = receiveProcessingRequest
		case receiveProcessingRequest:
			response, destinationPath, err := r.processResponse()
			if err != nil {
				receiveErr = err
				r.state = receiveError
				continue outer
			}

			r.response = response
			r.destinationPath = destinationPath
			r.state = receiveRespond
		case receiveRespond:
			err := r.sendResponse()
			if err != nil {
				receiveErr = err
				r.state = receiveError
				continue outer
			}

			if r.response.Accepted {
				r.state = receiveReceiving
				if r.updateStatus != nil {
					r.updateStatus(r.id, ActiveStatus)
				}
			} else {
				r.state = receiveDone
			}
		case receiveReceiving:
			_, err := r.receiveData()
			if err != nil {
				receiveErr = err
				r.state = receiveError
				continue outer
			}

			r.state = receiveSendingReceipt
		case receiveSendingReceipt:
			if err := r.sendReceipt(); err != nil {
				receiveErr = err
				r.state = receiveError
				continue outer
			}

			r.state = receiveDone
		case receiveDone, receiveError:
			break outer
		default:
			receiveErr = fmt.Errorf("invalid transfer receive state: %q", r.state)
			r.state = receiveError
			continue outer
		}
	}

	if cause := r.ctx.Err(); receiveErr != nil && cause != nil && !errors.Is(receiveErr, cause) {
		receiveErr = errors.Join(receiveErr, cause)
	}

	return &ReceiveResult{
		Request:         r.request,
		Response:        r.response,
		AcceptDecision:  r.decision,
		DestinationPath: r.destinationPath,
		Err:             receiveErr,
	}
}

func (r *receive) ingestRequst() error {
	if r.state != receiveIngestingRequest {
		return fmt.Errorf(
			"receive state is not %s in ingestRequst, got: %s",
			receiveIngestingRequest,
			r.state,
		)
	}

	if r.request == nil {
		return fmt.Errorf("receive request nil - not initialized properly")
	}

	err := wire.ReadMessage(r.stream, r.request)
	if err != nil {
		return err
	}

	if version := r.request.GetProtocolVersion(); version != metadata.TransferProtocolVersion {
		return fmt.Errorf("unsupported transfer request protocol version: %d", version)
	}
	if len(r.request.GetSha256()) != sha256.Size {
		return fmt.Errorf("invalid transfer SHA-256 checksum length: %d", len(r.request.GetSha256()))
	}

	return nil
}

func (r *receive) requestUserTransferAcceptance(transferId metadata.TransferId, done <-chan struct{}) error {
	payload := &RequestTransferAcceptancePayload{
		TransferId: transferId,
		Filename:   r.request.GetFilename(),
		FileSize:   r.request.GetFileSize(),
		Mime:       r.request.GetMime(),
		SenderName: r.request.GetSenderName(),
		Done:       done,
	}
	event, err := event.NewEvent(RequestTransferAcceptanceEvtName, payload)
	if err != nil {
		return err
	}

	err = r.emitAppEvent(event)
	if err != nil {
		return err
	}

	return nil
}

func (r *receive) userTransferAcceptanceDecision(decision TransferAcceptDecision) {
	r.acceptOnce.Do(func() {
		r.acceptTransferDecision <- decision
		close(r.acceptTransferDecision)
	})
}

func (r *receive) requestDownloadDestination(transferId metadata.TransferId, done <-chan struct{}) error {
	payload := &RequestDownloadDestinationPayload{TransferId: transferId, Done: done}
	event, err := event.NewEvent(RequestDownloadDestinationEvtName, payload)
	if err != nil {
		return err
	}

	err = r.emitAppEvent(event)
	if err != nil {
		return err
	}

	return nil
}

func (r *receive) userDownloadDestinationDecision(path string) error {
	if path == "" {
		return fmt.Errorf("userDownloadDestinationDecision destination path is empty")
	}

	if !filepath.IsAbs(path) {
		return fmt.Errorf("userDownloadDestinationDecision destination path must be absolute")
	}

	pathAbs := filepath.Clean(path)

	r.requestDestinationOnce.Do(func() {
		r.selectedDestination <- pathAbs
		close(r.selectedDestination)
	})

	return nil
}

func (r *receive) processResponse() (*models.TransferResponse, string, error) {
	if r.state != receiveProcessingRequest {
		return nil, "", fmt.Errorf(
			"receive state is not %s in processResponse, got: %s",
			receiveProcessingRequest,
			r.state,
		)
	}

	approvalCtx, cancel := context.WithTimeout(r.ctx, r.approvalWaitTimeoutDur)
	defer cancel()
	streamCtx := r.stream.Context()

	abortDone := make(chan struct{})
	stopAbort := context.AfterFunc(approvalCtx, func() {
		defer close(abortDone)

		r.abortStream()
	})

	abortStopped := false
	stopAbortAndWait := func() error {
		if !abortStopped {
			abortStopped = true

			if approvalCtx.Err() != nil || !stopAbort() {
				<-abortDone
			}
		}

		return approvalCtx.Err()
	}

	defer stopAbortAndWait()

	if err := approvalCtx.Err(); err != nil {
		return nil, "", fmt.Errorf("waiting for transfer approval: %w", err)
	}

	decision := TransferAccept
	if r.requireAcceptance {
		if r.updateStatus != nil {
			r.updateStatus(r.id, BlockedStatus)
		}

		if err := r.requestUserTransferAcceptance(r.getId(), approvalCtx.Done()); err != nil {
			return nil, "", err
		}

		select {
		case decision = <-r.acceptTransferDecision:
		case <-approvalCtx.Done():
			return nil, "", fmt.Errorf("waiting for transfer acceptance: %w", approvalCtx.Err())
		case <-streamCtx.Done():
			if err := approvalCtx.Err(); err != nil {
				return nil, "", err
			}
			return nil, "", context.Cause(streamCtx)
		}
	}

	r.decision = decision
	accepted := decision == TransferAccept || decision == TransferAcceptAndTrust
	response := &models.TransferResponse{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Id:              r.request.Id,
		Accepted:        accepted,
	}

	if !accepted {
		if err := stopAbortAndWait(); err != nil {
			return nil, "", fmt.Errorf("waiting for transfer acceptance: %w", err)
		}

		return response, "", nil
	}

	var destination string
	if r.downloadToDefaultPath {
		filename := r.request.GetFilename()
		if !filepath.IsAbs(r.defaultDownloadPath) {
			return nil, "", fmt.Errorf("default download path must be absolute")
		}

		if !filepath.IsLocal(filename) || filename == "." ||
			strings.ContainsAny(filename, "/\\") || strings.ContainsRune(filename, 0) {
			return nil, "", fmt.Errorf("invalid download filename: %q", filename)
		}

		destination = filepath.Join(r.defaultDownloadPath, filename)
	} else {
		if r.updateStatus != nil {
			r.updateStatus(r.id, BlockedStatus)
		}

		if err := r.requestDownloadDestination(r.getId(), approvalCtx.Done()); err != nil {
			return nil, "", err
		}

		select {
		case destination = <-r.selectedDestination:
		case <-approvalCtx.Done():
			return nil, "", fmt.Errorf(
				"waiting for download destination: %w",
				approvalCtx.Err(),
			)
		case <-streamCtx.Done():
			if err := approvalCtx.Err(); err != nil {
				return nil, "", err
			}
			return nil, "", context.Cause(streamCtx)
		}
	}

	if err := stopAbortAndWait(); err != nil {
		return nil, "", fmt.Errorf("waiting for download destination: %w", err)
	}

	return response, destination, nil
}

func (r *receive) sendResponse() error {
	if r.state != receiveRespond {
		return fmt.Errorf(
			"receive state is not %s in sendResponse, got: %s",
			receiveRespond,
			r.state,
		)
	}

	err := wire.WriteMessage(r.stream, r.response)
	if err != nil {
		return err
	}

	return nil
}

func (r *receive) sendReceipt() error {
	if r.state != receiveSendingReceipt {
		return fmt.Errorf("receive state is not %s in sendReceipt, got: %s", receiveSendingReceipt, r.state)
	}

	if err := wire.WriteMessage(r.stream, &models.TransferReceipt{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Committed:       true,
	}); err != nil {
		return fmt.Errorf("send transfer receipt: %w", err)
	}

	return nil
}

func (r *receive) requestDuplicatedFileHandling(destination string) error {
	if destination == "" {
		return fmt.Errorf("requestDuplicatedFileHandling destination path is empty")
	}

	payload := &ReceiveDuplicateFileNamePayload{TransferId: r.id, DestinationPath: destination, Done: r.ctx.Done()}
	event, err := event.NewEvent(ReceiveDuplicateFileNameEvtName, payload)
	if err != nil {
		return err
	}

	err = r.emitAppEvent(event)
	if err != nil {
		return err
	}

	return nil
}

func (r *receive) duplicatedFileHandlingDecision(mode file.WriterCommitMode) {
	r.handleDupDestinationOnce.Do(func() {
		r.handleDupDestination <- mode
		close(r.handleDupDestination)
	})
}

func (r *receive) receiveData() (totalBytes int, receiveErr error) {
	if r.state != receiveReceiving {
		return 0, fmt.Errorf(
			"receive state is not %s in receiveData, got: %s",
			receiveReceiving,
			r.state,
		)
	}

	if err := r.ctx.Err(); err != nil {
		return 0, err
	}

	writer, err := r.openWriter(r.destinationPath)
	if err != nil {
		return 0, err
	}

	committed := false
	defer func() {
		if !committed {
			if abortErr := writer.Abort(); abortErr != nil {
				receiveErr = errors.Join(receiveErr, abortErr)
			}
		}
	}()

	totalBytesRead := 0
	totalBytesWrote := 0
	buf := make([]byte, metadata.TransferReceiveBufferBytes)
	hash := sha256.New()
	reporter := newProgressReporter(r.id, metadata.TransferReceive, r.request.FileSize, r.emitAppEvent)
	reporter.emit()

	for {
		bytesRead, readErr := r.stream.Read(buf)
		totalBytesRead += bytesRead
		if uint64(totalBytesRead) > r.request.FileSize {
			reporter.emit()
			return totalBytesWrote, fmt.Errorf(
				"file size exceeded: expected at most %d bytes, received %d",
				r.request.FileSize,
				totalBytesRead,
			)
		}

		var writeErr error
		if bytesRead > 0 {
			bytesWrote, wErr := writer.Write(buf[:bytesRead])
			totalBytesWrote += bytesWrote
			if bytesWrote > 0 {
				hash.Write(buf[:bytesWrote])
				reporter.report(uint64(bytesWrote))
			}

			writeErr = wErr
			if writeErr == nil && bytesWrote != bytesRead {
				writeErr = io.ErrShortWrite
			}
		}

		if writeErr != nil {
			reporter.emit()
			return totalBytesWrote, writeErr
		}

		if errors.Is(readErr, io.EOF) {
			break
		}

		if readErr != nil {
			reporter.emit()
			return totalBytesWrote, readErr
		}
	}

	reporter.emit()

	if uint64(totalBytesRead) != r.request.FileSize {
		return totalBytesWrote, fmt.Errorf(
			"file size mismatch: expected %d bytes, received %d",
			r.request.FileSize,
			totalBytesRead,
		)
	}

	if totalBytesWrote != totalBytesRead {
		return totalBytesWrote, fmt.Errorf(
			"received/wrote byte count mismatch: read %d bytes, wrote %d bytes",
			totalBytesRead,
			totalBytesWrote,
		)
	}

	if !bytes.Equal(hash.Sum(nil), r.request.GetSha256()) {
		return totalBytesWrote, fmt.Errorf("file SHA-256 checksum mismatch")
	}

	err = writer.Close()
	if err != nil {
		return totalBytesWrote, err
	}

	if err := r.ctx.Err(); err != nil {
		return totalBytesWrote, err
	}

	err = writer.Commit(r.dupFileAction)
	if err != nil {
		if !errors.Is(err, file.DuplicateFileFound) {
			return totalBytesWrote, err
		}
		if r.dupFileAction == file.WriteCommitAbort {
			return totalBytesWrote, errors.Join(context.Canceled, err)
		}
		if r.dupFileAction != file.WriteCommitRaise {
			return totalBytesWrote, err
		}

		if r.updateStatus != nil {
			r.updateStatus(r.id, BlockedStatus)
		}

		err = r.requestDuplicatedFileHandling(r.destinationPath)
		if err != nil {
			return totalBytesWrote, err
		}

		var commitMode file.WriterCommitMode
		select {
		case mode, ok := <-r.handleDupDestination:
			if !ok {
				return totalBytesWrote, fmt.Errorf("duplicate file handling decision channel closed")
			}
			commitMode = mode
		case <-r.ctx.Done():
			return totalBytesWrote, r.ctx.Err()
		case <-r.stream.Context().Done():
			return totalBytesWrote, context.Cause(r.stream.Context())
		}

		if err := r.ctx.Err(); err != nil {
			return totalBytesWrote, err
		}

		if commitMode == file.WriteCommitAbort {
			return totalBytesWrote, context.Canceled
		}

		if r.updateStatus != nil {
			r.updateStatus(r.id, ActiveStatus)
		}

		if err = writer.Commit(commitMode); err != nil {
			return totalBytesWrote, err
		}
	}

	committed = true

	return totalBytesWrote, nil
}

func newReceiveTransfer(
	stream TransferStream,
	openWriter file.OpenWriterFunc,
	emitAppEvent event.EmitEventFunc,
	updateStatus updateTransferStatusFunc,
	ctx context.Context,
	cancel context.CancelFunc,
	approvalWaitTimeoutDur time.Duration,
	requireAcceptance bool,
	downloadToDefaultPath bool,
	defaultDownloadPath string,
	dupFileAction file.WriterCommitMode,
) *receive {
	return &receive{
		id:      "",
		state:   receiveInit,
		request: &models.TransferRequest{},
		ctx:     ctx,
		cancel:  cancel,

		approvalWaitTimeoutDur: approvalWaitTimeoutDur,
		requireAcceptance:      requireAcceptance,
		downloadToDefaultPath:  downloadToDefaultPath,
		defaultDownloadPath:    defaultDownloadPath,
		dupFileAction:          dupFileAction,
		consumed:               false,

		openWriter:             openWriter,
		stream:                 stream,
		acceptTransferDecision: make(chan TransferAcceptDecision, 1),
		selectedDestination:    make(chan string, 1),
		handleDupDestination:   make(chan file.WriterCommitMode, 1),
		emitAppEvent:           emitAppEvent,
		updateStatus:           updateStatus,
	}
}
