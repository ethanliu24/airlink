package transfer

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/logging"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
)

const idGenRetryTimes = 3

type Manager struct {
	logger    *slog.Logger
	transfers map[string]transfer
	mu        sync.Mutex
	workers   sync.WaitGroup
	closing   bool
	ctx       context.Context
	cancel    context.CancelFunc

	addr          net.Addr
	senderName    string
	openReader    file.OpenReaderFunc
	emitAppEvent  event.EmitEventFunc
	emitNodeEvent event.EmitEventFunc
	peerIsTrusted CheckPeerIsTrustedFunc
	settings      *storage.Document[documents.SettingsDocument]
	generateID    generateIdTransferFunc
}

func (m *Manager) Send(setupCtx context.Context, request SendRequest, openStream OpenSendStreamFunc) (TransferId, error) {
	ctx, cancel := context.WithCancel(m.ctx)
	t, err := newSendTransfer(ctx, cancel, setupCtx, request, m.openReader, openStream, m.emitAppEvent, m.addr, m.senderName)
	if err != nil {
		cancel()
		return "", err
	}

	id, err := m.register(setupCtx, t)
	if err != nil {
		cancel()
		t.closeSetup(err)
		return "", fmt.Errorf("register send transfer: %w", err)
	}

	go func() {
		defer m.workers.Done()
		result := t.run().(*SendResult)
		m.unregister(id)
		cancel()
		t.complete(result.Err)
		m.emitTransferCompletedEvent(
			SendTransferCompletedEvtName,
			id,
			"send",
			&SendTransferCompletedPayload{TransferId: id, Result: result},
		)
	}()

	return id, nil
}

func (m *Manager) Receive(stream TransferStream, peer *security.PeerIdentity) (TransferId, error) {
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
		ctx,
		cancel,
		metadata.TransferAcceptTimeout,
		!(trusted && settings.AutoAcceptTrustedPeers),
		settings.DownloadToDefaultLocation,
		settings.DefaultDownloadLocation,
		settings.DuplicateFileAction,
	)

	id, err := m.register(ctx, transfer)

	if err != nil {
		cancel()
		_ = stream.Close()
		return "", err
	}

	go func() {
		defer m.workers.Done()

		result := transfer.run()
		m.unregister(id)
		cancel()

		m.emitTransferCompletedEvent(
			ReceiveTransferCompletedEvtName,
			id,
			"receive",
			&ReceiveTransferCompletedPayload{TransferId: id, Result: result, Peer: peer},
		)
	}()

	return id, nil
}

func (m *Manager) register(ctx context.Context, t transfer) (TransferId, error) {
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
			t.setId(id)
			m.transfers[id] = t
			m.workers.Add(1)
			m.mu.Unlock()
			return id, nil
		}

		m.mu.Unlock()
	}

	return "", fmt.Errorf("manager receive transfer id generation max retries reached - impossible!")
}

func (m *Manager) getTransfer(id TransferId) (transfer, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	transfer, ok := m.transfers[id]
	return transfer, ok
}

func (m *Manager) unregister(id TransferId) {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.transfers, id)
}

func (m *Manager) getReceiveTransfer(id TransferId, callsite string) (*receive, error) {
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

func (m *Manager) SubmitTransferAcceptDecision(id TransferId, decision TransferAcceptDecision) error {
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

func (m *Manager) SubmitDownloadDestination(id TransferId, destination string) error {
	transfer, err := m.getReceiveTransfer(id, "SubmitDownloadDestination")
	if err != nil {
		return err
	}

	return transfer.userDownloadDestinationDecision(destination)
}

func (m *Manager) SubmitDuplicatedDestinationHandling(id TransferId, mode file.WriterCommitMode) error {
	transfer, err := m.getReceiveTransfer(id, "SubmitDuplicatedDestinationHandling")
	if err != nil {
		return err
	}

	transfer.duplicatedFileHandlingDecision(mode)
	return nil
}

func (m *Manager) CancelReceive(id TransferId) error {
	transfer, err := m.getReceiveTransfer(id, "CancelReceive")
	if err != nil {
		return err
	}

	transfer.cancel()

	return nil
}

func (m *Manager) getSendTransfer(id TransferId, callsite string) (*send, error) {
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

func (m *Manager) submitSendInput(id TransferId, input SendRequest) error {
	send, err := m.getSendTransfer(id, "SubmitSendInput")
	if err != nil {
		return err
	}
	if send.setup == nil {
		return fmt.Errorf("transfer is not awaiting send inputs - id: %s", id)
	}
	return send.submit(input)
}

func (m *Manager) SubmitSendFilePath(id TransferId, path string) error {
	if err := validateSendFilePath(path); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{FilePath: path})
}

func (m *Manager) SubmitSendPeerAddr(id TransferId, addr *net.UDPAddr) error {
	if err := validateSendPeerAddr(addr); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{PeerAddr: clonePeerAddr(addr)})
}

func (m *Manager) SubmitSendPeerId(id TransferId, peerId metadata.PeerId) error {
	if err := validateSendPeerId(peerId); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{PeerId: peerId})
}

func (m *Manager) SubmitSendPeer(id TransferId, peerId metadata.PeerId, addr *net.UDPAddr) error {
	if err := validateSendPeerId(peerId); err != nil {
		return err
	}
	if err := validateSendPeerAddr(addr); err != nil {
		return err
	}
	return m.submitSendInput(id, SendRequest{PeerId: peerId, PeerAddr: clonePeerAddr(addr)})
}

func (m *Manager) UpdateSendFilePath(id TransferId, path string) error {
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

func (m *Manager) CancelSend(id TransferId) error {
	transfer, err := m.getSendTransfer(id, "CancelSend")
	if err != nil {
		return err
	}
	transfer.cancel()
	return nil
}

func (m *Manager) emitTransferCompletedEvent(name string, id TransferId, direction string, payload any) {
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
	ctx context.Context,
	cancel context.CancelFunc,
	logger *slog.Logger,
) *Manager {
	return &Manager{
		logger:        logging.Component(logger, "transfer"),
		transfers:     make(map[string]transfer),
		ctx:           ctx,
		cancel:        cancel,
		addr:          addr,
		senderName:    senderName,
		openReader:    openReader,
		emitAppEvent:  emitAppEvent,
		emitNodeEvent: emitNodeEvent,
		peerIsTrusted: peerIsTrusted,
		settings:      settings,
		generateID:    generateTransferId,
	}
}
