package transfer

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer/models"
	"airlink/internal/wire"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// SendRequest contains the inputs for an outgoing transfer. Empty strings and
// a nil address indicate inputs that still need to be requested from the app.
type SendRequest struct {
	FilePath string
	PeerAddr *net.UDPAddr
	PeerId   metadata.PeerId
}

func (r SendRequest) hasAllInputs() bool {
	return r.FilePath != "" && r.PeerAddr != nil && r.PeerId != ""
}

type sendSetup struct {
	ctx        context.Context
	request    SendRequest
	openReader file.OpenReaderFunc
	openStream OpenSendStreamFunc
	onComplete func(error)

	mu      sync.Mutex
	pending string
	input   chan SendRequest
}

type sendState string

const (
	sendInit            sendState = "init"
	sendRequest         sendState = "request"
	sendWaitingResponse sendState = "waitingResponse"
	sendRejected        sendState = "rejected"
	sendSending         sendState = "sending"
	sendWaitingReceipt  sendState = "waitingReceipt"
	sendDone            sendState = "done"
	sendError           sendState = "error"
)

const mimeDetectionBufferSizeBytes = 512

type send struct {
	id        metadata.TransferId
	setIdOnce sync.Once

	setup    *sendSetup
	state    sendState
	request  *models.TransferRequest
	response *models.TransferResponse

	reader          file.Reader
	stream          TransferStream
	streamAbortOnce sync.Once
	ctx             context.Context
	cancel          context.CancelFunc
	emitAppEvent    event.EmitEventFunc
	updateStatus    updateTransferStatusFunc

	senderAddr           net.Addr
	senderName           string
	acceptWaitTimeoutDur time.Duration
	consumed             bool
}

type SendResult struct {
	Accepted     bool
	RejectReason *string
	Err          error
}

func (s *SendResult) isTransferResult() {}

func (s *send) getId() metadata.TransferId {
	return s.id
}

func (s *send) setId(id metadata.TransferId) {
	s.setIdOnce.Do(func() { s.id = id })
}

func (s *send) abortStream() {
	s.streamAbortOnce.Do(func() {
		s.stream.Abort()
	})
}

func (s *send) closeResources(writeClosed bool) error {
	if s.reader != nil {
		_ = s.reader.Close()
	}
	if !writeClosed && s.stream != nil {
		return s.stream.Close()
	}
	return nil
}

func (s *send) run() TransferResult {
	if s.setup != nil && s.stream == nil && s.getId() != "" && !s.consumed {
		stop := context.AfterFunc(s.setup.ctx, s.cancel)
		defer stop()
		if err := s.prepare(s.ctx); err != nil {
			if s.ctx.Err() != nil {
				err = s.ctx.Err()
			}
			s.consumed = true
			s.state = sendError
			return &SendResult{Err: err}
		}
	}

	result := &SendResult{}
	var accepted bool
	var rejectReason *string
	var sendErr error
	writeClosed := false

	if s.getId() == "" {
		sendErr = fmt.Errorf("transfer send cannot start, id not set - call setId(id) to set")
		s.state = sendError
	} else if s.consumed {
		sendErr = fmt.Errorf("<run> already called on a send")
		s.state = sendError
	}

	if !s.consumed {
		s.consumed = true
		abortDone := make(chan struct{})
		stopAbort := context.AfterFunc(s.ctx, func() {
			defer close(abortDone)

			s.abortStream()
		})

		defer func() {
			if s.ctx.Err() != nil || !stopAbort() {
				<-abortDone
				if result.Err == nil {
					result.Err = s.ctx.Err()
					s.state = sendError
				}
			}

			if err := s.closeResources(writeClosed); err != nil && result.Accepted && result.Err == nil {
				if cause := s.ctx.Err(); cause != nil {
					err = errors.Join(err, cause)
				}

				result.Err = fmt.Errorf("finish send stream: %w", err)
				s.state = sendError
			}
		}()
	}

outer:
	for {
		if err := s.ctx.Err(); err != nil && s.state != sendError {
			sendErr = err
			s.state = sendError
		}

		switch s.state {
		case sendInit:
			request, err := s.initRequest()
			if err != nil {
				sendErr = err
				s.state = sendError
				continue outer
			}

			s.request = request
			s.state = sendRequest
		case sendRequest:
			err := s.sendTransferRequest()
			if err != nil {
				sendErr = err
				s.state = sendError
				continue outer
			}

			s.state = sendWaitingResponse
		case sendWaitingResponse:
			err := s.recieveTransferResponse()
			if err != nil {
				sendErr = err
				s.state = sendError
				continue outer
			}

			if s.response.Accepted {
				accepted = true
				s.state = sendSending
				if s.updateStatus != nil {
					s.updateStatus(s.id, ActiveStatus)
				}
			} else {
				accepted = false
				rejectReason = s.response.RejectReason
				s.state = sendRejected
			}
		case sendSending:
			err := s.sendData()
			if err != nil {
				sendErr = err
				s.state = sendError
				continue outer
			}

			writeClosed = true
			if err := s.stream.Close(); err != nil {
				sendErr = fmt.Errorf("finish send stream: %w", err)
				s.state = sendError
				continue outer
			}

			s.state = sendWaitingReceipt
		case sendWaitingReceipt:
			if err := s.receiveReceipt(); err != nil {
				s.abortStream()
				sendErr = err
				s.state = sendError
				continue outer
			}

			s.state = sendDone
		case sendDone, sendRejected, sendError:
			break outer
		default:
			sendErr = fmt.Errorf("invalid transfer send state: %q", s.state)
			s.state = sendError
			continue outer
		}
	}

	if cause := s.ctx.Err(); sendErr != nil && cause != nil && !errors.Is(sendErr, cause) {
		sendErr = errors.Join(sendErr, cause)
	}

	result.Accepted = accepted
	result.RejectReason = rejectReason
	result.Err = sendErr

	return result
}

func (s *send) prepare(ctx context.Context) error {
	if err := s.collectInputs(); err != nil {
		return err
	}
	if s.id != "" && s.updateStatus != nil {
		s.updateStatus(s.id, PendingStatus)
	}
	stream, onComplete, err := s.setup.openStream(ctx, s.setup.request)
	if err != nil {
		return err
	}
	s.stream = stream
	s.setup.onComplete = onComplete
	if err = ctx.Err(); err == nil {
		s.reader, err = s.setup.openReader(s.setup.request.FilePath)
		if err != nil {
			err = fmt.Errorf("open source file: %w", err)
		}
	}
	if err != nil {
		s.closeSetup(err)
	}
	return err
}

func (s *send) closeSetup(err error) {
	_ = s.closeResources(false)
	s.complete(err)
}

func (s *send) complete(err error) {
	if s.setup.onComplete != nil {
		s.setup.onComplete(err)
		s.setup.onComplete = nil
	}
}

func (s *send) collectInputs() error {
	request := &s.setup.request
	if request.FilePath == "" {
		input, err := s.requestInput(RequestSendFilePathEvtName, func(done <-chan struct{}) any {
			return &RequestSendFilePathPayload{TransferId: s.id, Done: done}
		})
		if err != nil {
			return err
		}
		request.FilePath = input.FilePath
	}
	if request.PeerAddr == nil {
		filePath, peerId := request.FilePath, request.PeerId
		input, err := s.requestInput(RequestSendPeerAddrEvtName, func(done <-chan struct{}) any {
			return &RequestSendPeerAddrPayload{TransferId: s.id, FilePath: filePath, PeerId: peerId, Done: done}
		})
		if err != nil {
			return err
		}
		request.PeerAddr = input.PeerAddr
		if request.PeerId == "" {
			request.PeerId = input.PeerId
		}
	}
	if request.PeerId == "" {
		filePath, peerAddr := request.FilePath, clonePeerAddr(request.PeerAddr)
		input, err := s.requestInput(RequestSendPeerIdEvtName, func(done <-chan struct{}) any {
			return &RequestSendPeerIdPayload{TransferId: s.id, FilePath: filePath, PeerAddr: peerAddr, Done: done}
		})
		if err != nil {
			return err
		}
		request.PeerId = input.PeerId
	}
	return s.ctx.Err()
}

func (s *send) requestInput(name string, payload func(<-chan struct{}) any) (SendRequest, error) {
	if err := s.ctx.Err(); err != nil {
		return SendRequest{}, err
	}

	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()

	s.setup.mu.Lock()
	s.setup.pending = name
	s.setup.mu.Unlock()
	defer func() {
		s.setup.mu.Lock()
		s.setup.pending = ""
		s.setup.mu.Unlock()
	}()

	e, err := event.NewEvent(name, payload(ctx.Done()))
	if err != nil {
		return SendRequest{}, err
	}
	if err := s.emitAppEvent(e); err != nil {
		return SendRequest{}, err
	}

	select {
	case <-ctx.Done():
		return SendRequest{}, ctx.Err()
	case input := <-s.setup.input:
		return input, ctx.Err()
	}
}

func (s *send) submit(input SendRequest) error {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()

	if err := s.ctx.Err(); err != nil {
		return err
	}
	var matches bool
	switch s.setup.pending {
	case RequestSendFilePathEvtName:
		matches = input.FilePath != ""
	case RequestSendPeerAddrEvtName:
		matches = input.PeerAddr != nil
	case RequestSendPeerIdEvtName:
		matches = input.PeerId != ""
	}
	if !matches {
		return fmt.Errorf("send transfer %s is not awaiting the submitted input", s.id)
	}
	request := s.setup.request
	if input.PeerId != "" && request.PeerId != "" && input.PeerId != request.PeerId {
		return errors.New("selected peer ID does not match the send request")
	}
	if input.PeerAddr != nil && request.PeerAddr != nil && input.PeerAddr.String() != request.PeerAddr.String() {
		return errors.New("selected peer address does not match the send request")
	}
	s.setup.pending = ""
	s.setup.input <- input
	return nil
}

func (s *send) updateFilePath(path string) error {
	s.setup.mu.Lock()
	defer s.setup.mu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.setup.pending != RequestSendPeerAddrEvtName && s.setup.pending != RequestSendPeerIdEvtName {
		return fmt.Errorf("send transfer %s is not awaiting a recipient", s.id)
	}
	s.setup.request.FilePath = path
	return nil
}

func (s *send) initRequest() (*models.TransferRequest, error) {
	if s.state != sendInit {
		return nil, fmt.Errorf(
			"send state is not %s in initRequest, got: %s",
			sendInit,
			s.state,
		)
	}

	stat, err := s.reader.Stat()
	if err != nil {
		return nil, err
	}

	mimeType, err := s.detectMIME()
	if err != nil {
		return nil, err
	}

	checksum, err := s.calculateChecksum(stat.Size())
	if err != nil {
		return nil, err
	}

	host, _, err := net.SplitHostPort(s.senderAddr.String())
	if err != nil {
		return nil, err
	}

	uuid, err := uuid.NewV7()
	if err != nil {
		return nil, err
	}

	var createdAt *timestamppb.Timestamp
	if created := s.reader.CreationTime(); !created.IsZero() {
		createdAt = timestamppb.New(created)
	}

	return &models.TransferRequest{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Id:              uuid.String(),
		Filename:        stat.Name(),
		Extension:       filepath.Ext(stat.Name()),
		FileSize:        uint64(stat.Size()),
		CreatedAt:       createdAt,
		ModifiedAt:      timestamppb.New(stat.ModTime()),
		Mime:            mimeType,
		SenderIp:        host,
		SenderName:      s.senderName,
		EngineName:      metadata.EngineName,
		EngineVersion:   metadata.EngineVersion,
		Sha256:          checksum,
	}, nil
}

func (s *send) calculateChecksum(size int64) ([]byte, error) {
	hash := sha256.New()
	buf := make([]byte, metadata.TransferSendBufferBytes)

	var total int64
	for {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}

		n, err := s.reader.Read(buf)
		if n > 0 {
			hash.Write(buf[:n])
			total += int64(n)
			if total > size {
				return nil, fmt.Errorf("source file size changed while calculating checksum")
			}
		}

		if errors.Is(err, io.EOF) {
			break
		}

		if err != nil {
			return nil, fmt.Errorf("calculate source checksum: %w", err)
		}
	}

	if total != size {
		return nil, fmt.Errorf("source file size changed while calculating checksum")
	}

	if _, err := s.reader.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	return hash.Sum(nil), nil
}

func (s *send) detectMIME() (string, error) {
	buf := make([]byte, mimeDetectionBufferSizeBytes)

	n, err := io.ReadFull(s.reader, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}

	_, seekErr := s.reader.Seek(0, io.SeekStart)
	if seekErr != nil {
		return "", seekErr
	}

	if n == 0 {
		return "application/octet-stream", nil
	}

	return http.DetectContentType(buf[:n]), nil
}

func (s *send) sendTransferRequest() error {
	if s.state != sendRequest {
		return fmt.Errorf(
			"send state is not %s in sendTransferRequest, got: %s",
			sendRequest,
			s.state,
		)
	}

	err := wire.WriteMessage(s.stream, s.request)
	if err != nil {
		return err
	}

	return nil
}

func (s *send) recieveTransferResponse() error {
	if s.state != sendWaitingResponse {
		return fmt.Errorf(
			"send state is not %s in recieveTransferResponse, got: %s",
			sendWaitingResponse,
			s.state,
		)
	}

	if s.response == nil {
		return fmt.Errorf("send response not initialized in recieveTransferResponse")
	}

	approvalCtx, cancel := context.WithTimeout(s.ctx, s.acceptWaitTimeoutDur)
	defer cancel()

	abortDone := make(chan struct{})
	stopAbort := context.AfterFunc(approvalCtx, func() {
		defer close(abortDone)

		s.abortStream()
	})

	err := wire.ReadMessage(s.stream, s.response)

	if approvalCtx.Err() != nil || !stopAbort() {
		<-abortDone
	}

	if cause := approvalCtx.Err(); cause != nil {
		return fmt.Errorf("waiting for transfer approval: %w", cause)
	}

	if err != nil {
		return err
	}

	if version := s.response.GetProtocolVersion(); version != metadata.TransferProtocolVersion {
		return fmt.Errorf("unsupported transfer response protocol version: %d", version)
	}

	return nil
}

func (s *send) sendData() error {
	if s.state != sendSending {
		return fmt.Errorf(
			"send state is not %s in sendData, got: %s",
			sendSending,
			s.state,
		)
	}

	buf := make([]byte, metadata.TransferSendBufferBytes)
	reporter := newProgressReporter(s.id, metadata.TransferSend, s.request.FileSize, s.emitAppEvent)
	writer := newProgressWriter(s.stream, reporter)
	reporter.emit()
	defer reporter.emit()

	n, err := io.CopyBuffer(writer, io.LimitReader(s.reader, int64(s.request.FileSize)), buf)
	if err != nil {
		return fmt.Errorf("failed to send file data: %w", err)
	}
	if uint64(n) != s.request.FileSize {
		return fmt.Errorf("source file size changed during transfer: expected %d bytes, sent %d", s.request.FileSize, n)
	}
	var extra [1]byte
	if _, err := io.ReadFull(s.reader, extra[:]); err != io.EOF {
		s.abortStream()
		if err != nil {
			return fmt.Errorf("read end of source file: %w", err)
		}
		return fmt.Errorf("source file size changed during transfer: expected %d bytes", s.request.FileSize)
	}

	return nil
}

func (s *send) receiveReceipt() error {
	if err := s.stream.SetDeadline(time.Now().Add(metadata.TransferReceiptTimeout)); err != nil {
		return fmt.Errorf("set transfer receipt deadline: %w", err)
	}

	var receipt models.TransferReceipt
	if err := wire.ReadMessage(s.stream, &receipt); err != nil {
		return fmt.Errorf("wait for receiver receipt: %w", err)
	}

	if receipt.GetProtocolVersion() != metadata.TransferProtocolVersion {
		return fmt.Errorf("unsupported transfer receipt protocol version: %d", receipt.GetProtocolVersion())
	}

	if !receipt.GetCommitted() {
		return fmt.Errorf("receiver did not commit the transfer")
	}

	return nil
}

func clonePeerAddr(addr *net.UDPAddr) *net.UDPAddr {
	if addr == nil {
		return nil
	}
	return &net.UDPAddr{IP: slices.Clone(addr.IP), Port: addr.Port, Zone: addr.Zone}
}

func validateSendPeerAddr(addr *net.UDPAddr) error {
	if addr == nil || addr.IP.To16() == nil || addr.IP.IsUnspecified() || addr.Port <= 0 || addr.Port > 65535 {
		return errors.New("send peer address must specify an IP and valid port")
	}
	return nil
}

func validateSendFilePath(path string) error {
	if path == "" {
		return errors.New("send file path is empty")
	}
	return nil
}

func validateSendPeerId(peerId metadata.PeerId) error {
	if err := uuid.Validate(peerId); err != nil {
		return fmt.Errorf("invalid peer ID: %w", err)
	}
	return nil
}

func newSendTransfer(
	ctx context.Context,
	cancel context.CancelFunc,
	setupCtx context.Context,
	request SendRequest,
	openReader file.OpenReaderFunc,
	openStream OpenSendStreamFunc,
	emitAppEvent event.EmitEventFunc,
	updateStatus updateTransferStatusFunc,
	addr net.Addr,
	senderName string,
) (*send, error) {
	if request.PeerAddr != nil {
		if err := validateSendPeerAddr(request.PeerAddr); err != nil {
			return nil, err
		}
	}
	request.PeerAddr = clonePeerAddr(request.PeerAddr)
	s := &send{
		state:                sendInit,
		response:             &models.TransferResponse{},
		ctx:                  ctx,
		cancel:               cancel,
		emitAppEvent:         emitAppEvent,
		updateStatus:         updateStatus,
		senderAddr:           addr,
		senderName:           senderName,
		acceptWaitTimeoutDur: metadata.TransferAcceptTimeout,
		setup: &sendSetup{
			ctx:        setupCtx,
			request:    request,
			openReader: openReader,
			openStream: openStream,
			input:      make(chan SendRequest, 1),
		},
	}
	// Preserve synchronous setup errors for callers that supply every input.
	if request.hasAllInputs() {
		if err := s.prepare(setupCtx); err != nil {
			return nil, err
		}
	}
	return s, nil
}
