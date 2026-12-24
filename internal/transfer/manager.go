package transfer

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"
	"airlink/internal/transfer/models"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const idGenRetryTimes = 3
const transferHistoryLimit = 1000

var errTransferHistoryIDExists = errors.New("transfer history ID already exists")

type TransferStatus string

const (
	DraftStatus     TransferStatus = "draft"   // Send awaiting required inputs.
	PendingStatus   TransferStatus = "pending" // Preparing, connecting or awaiting remote acceptance.
	BlockedStatus   TransferStatus = "blocked" // Receive awaiting local input.
	ActiveStatus    TransferStatus = "active"  // Transferring data or finalizing.
	SucceededStatus TransferStatus = TransferStatus(metadata.TransferSucceeded)
	FailedStatus    TransferStatus = TransferStatus(metadata.TransferFailed)
	CanceledStatus  TransferStatus = TransferStatus(metadata.TransferCanceled)
	DeclinedStatus  TransferStatus = TransferStatus(metadata.TransferDeclined)
	TimedOutStatus  TransferStatus = TransferStatus(metadata.TransferTimedOut)
)

type updateTransferStatusFunc func(metadata.TransferId, TransferStatus)

type transferEntry struct {
	transfer  transfer
	status    TransferStatus
	direction metadata.TransferDirection
}

type Manager struct {
	logger    *slog.Logger
	transfers map[metadata.TransferId]*transferEntry
	mu        sync.Mutex
	workers   sync.WaitGroup
	closing   bool
	ctx       context.Context
	cancel    context.CancelFunc

	addr            net.Addr
	senderName      string
	openReader      file.OpenReaderFunc
	emitAppEvent    event.EmitEventFunc
	emitNodeEvent   event.EmitEventFunc
	peerIsTrusted   CheckPeerIsTrustedFunc
	settings        *storage.Document[documents.SettingsDocument]
	transferHistory *storage.Document[documents.TransferHistoryDocument]
	generateID      generateIdTransferFunc
}

func (m *Manager) Send(setupCtx context.Context, request SendRequest, openStream OpenSendStreamFunc) (metadata.TransferId, error) {
	ctx, cancel := context.WithCancel(m.ctx)
	t, err := newSendTransfer(ctx, cancel, setupCtx, request, m.openReader, openStream, m.emitAppEvent, m.updateTransferStatus, m.addr, m.senderName)
	if err != nil {
		cancel()
		return "", err
	}

	initialStatus := DraftStatus
	if request.hasAllInputs() {
		initialStatus = PendingStatus
	}

	id, err := m.register(setupCtx, &transferEntry{transfer: t, status: initialStatus, direction: metadata.TransferSend})
	if err != nil {
		cancel()
		t.closeSetup(err)
		return "", fmt.Errorf("register send transfer: %w", err)
	}

	go func() {
		defer m.workers.Done()
		m.emitTransferStatusChanged(id, metadata.TransferSend, initialStatus)
		result := t.run().(*SendResult)
		outcome, code := classifyTransferOutcome(result.Accepted, result.Err)
		t.setup.mu.Lock()
		input := t.setup.request
		t.setup.mu.Unlock()
		record := documents.TransferHistoryEntry{
			TransferId: id,
			Outcome:    outcome,
			Code:       code,
			PeerId:     input.PeerId,
		}
		if input.FilePath != "" {
			record.Filename = filepath.Base(input.FilePath)
		}
		m.finishTransfer(record, t.request)
		m.unregister(id)
		cancel()
		t.complete(result.Err)
		m.emitTransferCompletedEvent(
			SendTransferCompletedEvtName,
			id,
			"send",
			&SendTransferCompletedPayload{TransferId: id, Result: result, Outcome: outcome, Code: code},
		)
	}()

	return id, nil
}

func (m *Manager) Receive(stream TransferStream, peer *security.PeerIdentity) (metadata.TransferId, error) {
	m.mu.Lock()
	closing := m.closing
	m.mu.Unlock()
	if closing {
		stream.Abort()
		_ = stream.Close()
		return "", context.Canceled
	}

	trusted, err := m.peerIsTrusted(peer)
	if err != nil {
		stream.Abort()
		_ = stream.Close()
		return "", err
	}

	settings, err := m.settings.Read()
	if err != nil {
		stream.Abort()
		_ = stream.Close()
		return "", err
	}

	ctx, cancel := context.WithCancel(m.ctx)
	transfer := newReceiveTransfer(
		stream,
		file.OpenWriter,
		m.emitAppEvent,
		m.updateTransferStatus,
		ctx,
		cancel,
		metadata.TransferAcceptTimeout,
		!(trusted && settings.AutoAcceptTrustedPeers),
		settings.DownloadToDefaultLocation,
		settings.DefaultDownloadLocation,
		settings.DuplicateFileAction,
	)

	id, err := m.register(ctx, &transferEntry{transfer: transfer, status: PendingStatus, direction: metadata.TransferReceive})

	if err != nil {
		cancel()
		_ = stream.Close()
		return "", err
	}

	go func() {
		defer m.workers.Done()

		m.emitTransferStatusChanged(id, metadata.TransferReceive, PendingStatus)
		result := transfer.run().(*ReceiveResult)
		if result.Err == nil && result.Response == nil {
			result.Err = errors.New("missing transfer response")
		}

		outcome, code := classifyTransferOutcome(result.Response.GetAccepted(), result.Err)
		record := documents.TransferHistoryEntry{
			TransferId: id,
			Outcome:    outcome,
			Code:       code,
			PeerName:   result.Request.GetSenderName(),
		}

		if peer != nil {
			record.PeerId = peer.PeerID()
		}

		if outcome == metadata.TransferSucceeded {
			record.DestinationPath = result.DestinationPath
		}

		m.finishTransfer(record, result.Request)
		m.unregister(id)
		cancel()

		m.emitTransferCompletedEvent(
			ReceiveTransferCompletedEvtName,
			id,
			"receive",
			&ReceiveTransferCompletedPayload{TransferId: id, Result: result, Peer: peer, Outcome: outcome, Code: code},
		)
	}()

	return id, nil
}

func (m *Manager) register(ctx context.Context, entry *transferEntry) (metadata.TransferId, error) {
	for range idGenRetryTimes {
		id, err := m.generateID()
		if err != nil {
			return "", err
		}

		if id == "" {
			return "", errors.New("transfer ID generator returned an empty ID")
		}

		m.mu.Lock()
		if m.closing {
			m.mu.Unlock()
			return "", context.Canceled
		}

		if err := m.ctx.Err(); err != nil {
			m.mu.Unlock()
			return "", err
		}

		if err := ctx.Err(); err != nil {
			m.mu.Unlock()
			return "", err
		}

		_, used := m.transfers[id]
		if !used {
			if err := m.storeTransferHistory(id, entry.direction); err != nil {
				m.mu.Unlock()
				if errors.Is(err, errTransferHistoryIDExists) {
					continue
				}
				return "", fmt.Errorf("store transfer history: %w", err)
			}
			entry.transfer.setId(id)
			m.transfers[id] = entry
			m.workers.Add(1)
			m.mu.Unlock()
			return id, nil
		}

		m.mu.Unlock()
	}

	return "", fmt.Errorf("manager receive transfer id generation max retries reached - impossible!")
}

func (m *Manager) storeTransferHistory(id metadata.TransferId, direction metadata.TransferDirection) error {
	if m.transferHistory == nil {
		return nil
	}

	record := documents.TransferHistoryEntry{
		TransferId: id,
		Direction:  direction,
		StartedAt:  time.Now().UTC(),
	}

	return m.transferHistory.Update(func(history *documents.TransferHistoryDocument) error {
		for _, entry := range history.Entries {
			if entry.TransferId == id {
				return errTransferHistoryIDExists
			}
		}

		excess := len(history.Entries) + 1 - transferHistoryLimit
		if excess > 0 {
			history.Entries = slices.DeleteFunc(history.Entries, func(entry documents.TransferHistoryEntry) bool {
				if excess <= 0 || m.transfers[entry.TransferId] != nil {
					return false
				}
				excess--
				return true
			})

			if excess > 0 {
				return errors.New("transfer history is full of active transfers")
			}
		}

		history.Entries = append(history.Entries, record)
		return nil
	})
}

func (m *Manager) finishTransfer(record documents.TransferHistoryEntry, request *models.TransferRequest) {
	if m.transferHistory != nil {
		finishedAt := time.Now().UTC()
		record.FinishedAt = &finishedAt
		if request != nil {
			record.Filename = request.GetFilename()
			size := request.GetFileSize()
			record.SizeBytes = &size
		}

		err := m.transferHistory.Update(func(history *documents.TransferHistoryDocument) error {
			for i, entry := range history.Entries {
				if entry.TransferId == record.TransferId {
					record.Direction = entry.Direction
					record.StartedAt = entry.StartedAt
					history.Entries[i] = record
					return nil
				}
			}
			return errors.New("transfer history record is missing")
		})

		if err != nil && m.logger != nil {
			logging.Failure(m.logger, slog.LevelWarn, "Could not update transfer history", "finish_transfer_history", "transfer_history_update_failed", err, slog.String("transfer_id", record.TransferId))
		}
	}

	m.updateTransferStatus(record.TransferId, TransferStatus(record.Outcome))
}

func (m *Manager) updateTransferStatus(id metadata.TransferId, status TransferStatus) {
	m.mu.Lock()
	entry, ok := m.transfers[id]
	if !ok || entry.status == status {
		m.mu.Unlock()
		return
	}
	entry.status = status
	direction := entry.direction
	m.mu.Unlock()
	m.emitTransferStatusChanged(id, direction, status)
}

func (m *Manager) emitTransferStatusChanged(id metadata.TransferId, direction metadata.TransferDirection, status TransferStatus) {
	if m.emitAppEvent == nil {
		return
	}
	e, err := event.NewEvent(TransferStatusChangedEvtName, &TransferStatusChangedPayload{
		TransferId: id,
		Direction:  direction,
		Status:     status,
	})
	if err == nil {
		err = m.emitAppEvent(e)
	}
	// Status notifications must not interrupt a transfer.
	if err != nil && !errors.Is(err, event.ErrManagerClosed) && m.logger != nil {
		logging.Failure(m.logger, slog.LevelWarn, "Could not publish transfer status", "emit_status", "status_delivery_failed", err, slog.String("transfer_id", id), slog.String("status", string(status)))
	}
}

func classifyTransferOutcome(accepted bool, err error) (metadata.TransferOutcome, metadata.TransferCode) {
	_, idleTimeout := errors.AsType[*quic.IdleTimeoutError](err)
	streamError, streamCanceled := errors.AsType[*quic.StreamError](err)
	connectionError, connectionCanceled := errors.AsType[*quic.ApplicationError](err)

	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), idleTimeout:
		return metadata.TransferTimedOut, metadata.TransferTimedOutCode
	case errors.Is(err, context.Canceled),
		streamCanceled && streamError.Remote && streamError.ErrorCode == metadata.StreamCancelCode,
		connectionCanceled && connectionError.Remote && connectionError.ErrorCode == metadata.ConnectionCancelCode:
		return metadata.TransferCanceled, metadata.TransferCanceledCode
	case err != nil:
		return metadata.TransferFailed, metadata.TransferFailedCode
	case accepted:
		return metadata.TransferSucceeded, metadata.TransferSucceededCode
	default:
		return metadata.TransferDeclined, metadata.TransferDeclinedCode
	}
}

func (m *Manager) getTransfer(id metadata.TransferId) (transfer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	entry, ok := m.transfers[id]
	if !ok {
		return nil, false
	}
	return entry.transfer, true
}

func (m *Manager) unregister(id metadata.TransferId) {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.transfers, id)
}

func (m *Manager) getReceiveTransfer(id metadata.TransferId, callsite string) (*receive, error) {
	receiveTransfer, exist := m.getTransfer(id)
	if !exist {
		return nil, fmt.Errorf("%s receive transfer does not exist - id: %s", callsite, id)
	}

	transfer, ok := receiveTransfer.(*receive)
	if !ok {
		return nil, fmt.Errorf("%s transfer is not a receive transfer - id: %s", callsite, id)
	}

	return transfer, nil
}

func (m *Manager) SubmitTransferAcceptDecision(id metadata.TransferId, decision TransferAcceptDecision) error {
	switch decision {
	case TransferDecline, TransferAccept, TransferAcceptAndTrust:
	default:
		return fmt.Errorf("invalid transfer acceptance decision: %d", decision)
	}

	transfer, err := m.getReceiveTransfer(id, "SubmitTransferAcceptDecision")
	if err != nil {
		return err
	}

	transfer.userTransferAcceptanceDecision(decision)
	return nil
}

func (m *Manager) SubmitDownloadDestination(id metadata.TransferId, destination string) error {
	transfer, err := m.getReceiveTransfer(id, "SubmitDownloadDestination")
	if err != nil {
		return err
	}

	return transfer.userDownloadDestinationDecision(destination)
}

func (m *Manager) SubmitDuplicatedDestinationHandling(id metadata.TransferId, mode file.WriterCommitMode) error {
	transfer, err := m.getReceiveTransfer(id, "SubmitDuplicatedDestinationHandling")
	if err != nil {
		return err
	}

	transfer.duplicatedFileHandlingDecision(mode)
	return nil
}

func (m *Manager) CancelReceive(id metadata.TransferId) error {
	transfer, err := m.getReceiveTransfer(id, "CancelReceive")
	if err != nil {
		return err
	}

	transfer.cancel()

	return nil
}

func (m *Manager) getSendTransfer(id metadata.TransferId, callsite string) (*send, error) {
	sendTransfer, exist := m.getTransfer(id)
	if !exist {
		return nil, fmt.Errorf("%s send transfer does not exist - id: %s", callsite, id)
	}

	transfer, ok := sendTransfer.(*send)
	if !ok {
		return nil, fmt.Errorf("%s transfer is not a send transfer - id: %s", callsite, id)
	}
	return transfer, nil
}

func (m *Manager) submitSendInput(id metadata.TransferId, input SendRequest) error {
	send, err := m.getSendTransfer(id, "SubmitSendInput")
	if err != nil {
		return err
	}
	if send.setup == nil {
		return fmt.Errorf("transfer is not awaiting send inputs - id: %s", id)
	}
	return send.submit(input)
}

func (m *Manager) SubmitSendFilePath(id metadata.TransferId, path string) error {
	if err := validateSendFilePath(path); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{FilePath: path})
}

func (m *Manager) SubmitSendPeerAddr(id metadata.TransferId, addr *net.UDPAddr) error {
	if err := validateSendPeerAddr(addr); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{PeerAddr: clonePeerAddr(addr)})
}

func (m *Manager) SubmitSendPeerId(id metadata.TransferId, peerId metadata.PeerId) error {
	if err := validateSendPeerId(peerId); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{PeerId: peerId})
}

func (m *Manager) SubmitSendPeer(id metadata.TransferId, peerId metadata.PeerId, addr *net.UDPAddr) error {
	if err := validateSendPeerId(peerId); err != nil {
		return err
	}
	if err := validateSendPeerAddr(addr); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{PeerId: peerId, PeerAddr: clonePeerAddr(addr)})
}

func (m *Manager) UpdateSendFilePath(id metadata.TransferId, path string) error {
	if err := validateSendFilePath(path); err != nil {
		return err
	}
	t, err := m.getSendTransfer(id, "UpdateSendFilePath")
	if err != nil {
		return err
	}
	if t.setup == nil {
		return fmt.Errorf("transfer is not awaiting send inputs - id: %s", id)
	}
	return t.updateFilePath(path)
}

func (m *Manager) CancelSend(id metadata.TransferId) error {
	transfer, err := m.getSendTransfer(id, "CancelSend")
	if err != nil {
		return err
	}
	transfer.cancel()
	return nil
}

func (m *Manager) emitTransferCompletedEvent(name string, id metadata.TransferId, direction string, payload any) {
	completed, err := event.NewEvent(name, payload)
	if err == nil {
		err = m.emitNodeEvent(completed)
	}

	if err != nil && !errors.Is(err, event.ErrManagerClosed) {
		logging.Failure(
			m.logger,
			slog.LevelError,
			"Could not publish transfer completion",
			"emit_completion",
			"completion_delivery_failed",
			err,
			slog.String("transfer_id", id),
			slog.String("direction", direction),
		)
	}
}

func (m *Manager) CleanUp() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.closing = true
	m.cancel()
}

// Wait waits for admitted transfers after CleanUp closes worker admission.
func (m *Manager) Wait() {
	m.workers.Wait()
}

func NewManager(
	addr net.Addr,
	senderName string,
	openReader file.OpenReaderFunc,
	emitAppEvent event.EmitEventFunc,
	emitNodeEvent event.EmitEventFunc,
	peerIsTrusted CheckPeerIsTrustedFunc,
	settings *storage.Document[documents.SettingsDocument],
	transferHistory *storage.Document[documents.TransferHistoryDocument],
	ctx context.Context,
	cancel context.CancelFunc,
	logger *slog.Logger,
) *Manager {
	return &Manager{
		logger:          logging.Component(logger, "transfer"),
		transfers:       make(map[metadata.TransferId]*transferEntry),
		ctx:             ctx,
		cancel:          cancel,
		addr:            addr,
		senderName:      senderName,
		openReader:      openReader,
		emitAppEvent:    emitAppEvent,
		emitNodeEvent:   emitNodeEvent,
		peerIsTrusted:   peerIsTrusted,
		settings:        settings,
		transferHistory: transferHistory,
		generateID:      generateTransferId,
	}
}
