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
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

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
	id        TransferId
	setIdOnce sync.Once

	state    sendState
	request  *models.TransferRequest
	response *models.TransferResponse

	reader          file.Reader
	stream          TransferStream
	streamAbortOnce sync.Once
	ctx             context.Context
	cancel          context.CancelFunc
	emitAppEvent    event.EmitEventFunc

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

func (s *send) getId() TransferId {
	return s.id
}

func (s *send) setId(id TransferId) {
	s.setIdOnce.Do(func() { s.id = id })
}

func (s *send) abortStream() {
	s.streamAbortOnce.Do(func() {
		s.stream.Abort()
	})
}

func (s *send) run() TransferResult {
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

			_ = s.reader.Close()
			if writeClosed {
				return
			}
			if err := s.stream.Close(); err != nil && result.Accepted && result.Err == nil {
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
	reporter := newProgressReporter(s.id, TransferSend, s.request.FileSize, s.emitAppEvent)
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

// Assume caller will handle opening and closing the file and stream
func newSendTransfer(
	ctx context.Context,
	cancel context.CancelFunc,
	emitAppEvent event.EmitEventFunc,
	reader file.Reader,
	stream TransferStream,
	senderAddr net.Addr,
	senderName string,
	acceptWaitTimeoutDur time.Duration,
) *send {
	return &send{
		state:                sendInit,
		response:             &models.TransferResponse{},
		reader:               reader,
		stream:               stream,
		ctx:                  ctx,
		cancel:               cancel,
		emitAppEvent:         emitAppEvent,
		senderAddr:           senderAddr,
		senderName:           senderName,
		acceptWaitTimeoutDur: acceptWaitTimeoutDur,
		consumed:             false,
	}
}
