package node

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/security/models"
	"airlink/internal/transfer"

	transferModels "airlink/internal/transfer/models"
	"airlink/internal/transport"
	"airlink/internal/wire"
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/require"
)

type mockReceiver struct {
	listenFunc  func(tlsCfg *tls.Config, quicCfg *quic.Config) error
	cleanUpFunc func()
}

func (m *mockReceiver) Listen(tlsCfg *tls.Config, quicCfg *quic.Config) error {
	return m.listenFunc(tlsCfg, quicCfg)
}

func (m *mockReceiver) CleanUp() {
	m.cleanUpFunc()
}

type mockListener struct {
	acceptFunc func(context.Context) (transport.Conn, error)
	closeFunc  func() error
}

func (l *mockListener) Accept(ctx context.Context) (transport.Conn, error) {
	return l.acceptFunc(ctx)
}

func (l *mockListener) Close() error {
	return l.closeFunc()
}

func mockListen(network string, address *net.UDPAddr) (*net.UDPConn, error) {
	return &net.UDPConn{}, nil
}

func newBoundTestNode(t *testing.T) *P2PNode {
	t.Helper()

	docs, err := openDocumentsIn(t.TempDir(), documents.KeyStoreFile)
	require.NoError(t, err)
	require.NoError(t, docs.Settings.Update(func(settings *documents.SettingsDocument) error {
		settings.DownloadToDefaultLocation = false
		return nil
	}))

	addr, err := createUDPAddress(nodeTestIP, 0)
	require.NoError(t, err)

	node, err := newP2PNode(addr, docs, net.ListenUDP, file.OpenReader, newNoopMDNSDiscovery, nil)
	if errors.Is(err, os.ErrPermission) {
		t.Skipf("loopback UDP unavailable: %v", err)
	}
	require.NoError(t, err)
	t.Cleanup(func() { _ = node.transport.Conn.Close() })
	t.Cleanup(node.Cleanup)

	return node
}

func newLoopbackTestNode(t *testing.T, handler event.EventHandlerFunc) *P2PNode {
	t.Helper()

	node := newBoundTestNode(t)
	require.NoError(t, node.RegisterEventHandler(handler))
	require.NoError(t, node.Start())

	return node
}

func assertNodeProgress(t *testing.T, reports []*transfer.ProgressReportPayload, id metadata.TransferId, direction transfer.TransferDirection, total uint64) {
	t.Helper()
	require.GreaterOrEqual(t, len(reports), 2)
	var previous uint64
	for _, report := range reports {
		require.Equal(t, id, report.TransferId)
		require.Equal(t, direction, report.Direction)
		require.Equal(t, total, report.TotalBytes)
		require.GreaterOrEqual(t, report.BytesProcessed, previous)
		previous = report.BytesProcessed
	}
	require.Zero(t, reports[0].BytesProcessed)
	require.Equal(t, total, previous)
}

func TestTrustedPeerReceiveApproval(t *testing.T) {
	t.Parallel()

	receiveEvents := make(chan event.Event, 4)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		if e.Name() != transfer.TransferStatusChangedEvtName {
			receiveEvents <- e
		}
		return nil
	})
	sender := newLoopbackTestNode(t, func(event.Event) error { return nil })
	pin := func(local, remote *P2PNode) {
		fingerprint := remote.identity.Fingerprint()
		require.NoError(t, local.trustedPeersDocument.Write(&documents.TrustedPeersDocument{
			Peers: map[metadata.PeerId]documents.TrustedPeer{
				remote.nodeId: {Fingerprint: hex.EncodeToString(fingerprint[:])},
			},
		}))
	}
	pin(sender, receiver)

	filePath := filepath.Join(t.TempDir(), "file.txt")
	require.NoError(t, os.WriteFile(filePath, []byte("hello"), 0600))
	_, err := sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath)
	require.NoError(t, err)

	select {
	case got := <-receiveEvents:
		require.Equal(t, transfer.RequestTransferAcceptanceEvtName, got.Name())
		payload, ok := got.Payload().(*transfer.RequestTransferAcceptancePayload)
		require.True(t, ok)
		require.NoError(t, receiver.SubmitTransferAcceptDecision(payload.TransferId, transfer.TransferDecline))
	case <-time.After(nodeTestTimeout):
		t.Fatal("unknown peer did not trigger a manual acceptance prompt")
	}
	require.Equal(t, transfer.TransferDeclined, nextTransferOutcome(t, receiveEvents).Outcome)

	pin(receiver, sender)
	_, err = sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath)
	require.NoError(t, err)
	destination := filepath.Join(t.TempDir(), "received.txt")
	select {
	case got := <-receiveEvents:
		require.Equal(t, transfer.RequestDownloadDestinationEvtName, got.Name())
		payload, ok := got.Payload().(*transfer.RequestDownloadDestinationPayload)
		require.True(t, ok)
		require.NoError(t, receiver.SubmitDownloadDestination(payload.TransferId, destination))
	case <-time.After(nodeTestTimeout):
		t.Fatal("auto-accepted transfer did not request a destination")
	}
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(destination)
		return err == nil && string(data) == "hello"
	}, nodeTestTimeout, time.Millisecond)
	var progress []*transfer.ProgressReportPayload
	for {
		e := nextAppEvent(t, receiveEvents)
		if e.Name() == transfer.ProgressReportEvtName {
			progress = append(progress, e.Payload().(*transfer.ProgressReportPayload))
			continue
		}
		require.Equal(t, transfer.TransferFinishedEvtName, e.Name())
		finished := e.Payload().(*transfer.TransferFinishedPayload)
		require.Equal(t, transfer.TransferSucceeded, finished.Outcome)
		assertNodeProgress(t, progress, finished.TransferId, transfer.TransferReceive, 5)
		break
	}

	require.NoError(t, receiver.UpdateSettings(func(settings *documents.SettingsDocument) error {
		settings.AutoAcceptTrustedPeers = false
		return nil
	}))
	_, err = sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath)
	require.NoError(t, err)
	select {
	case got := <-receiveEvents:
		require.Equal(t, transfer.RequestTransferAcceptanceEvtName, got.Name())
		payload, ok := got.Payload().(*transfer.RequestTransferAcceptancePayload)
		require.True(t, ok)
		require.NoError(t, receiver.SubmitTransferAcceptDecision(payload.TransferId, transfer.TransferDecline))
	case <-time.After(nodeTestTimeout):
		t.Fatal("trusted peer did not trigger approval with auto-accept disabled")
	}
	require.Equal(t, transfer.TransferDeclined, nextTransferOutcome(t, receiveEvents).Outcome)

	require.NoError(t, receiver.UpdateSettings(func(settings *documents.SettingsDocument) error {
		settings.AutoAcceptTrustedPeers = true
		return nil
	}))

	removed, err := receiver.ForgetPeer(sender.nodeId)
	require.NoError(t, err)
	require.True(t, removed)
	_, err = sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath)
	require.NoError(t, err)
	select {
	case got := <-receiveEvents:
		require.Equal(t, transfer.RequestTransferAcceptanceEvtName, got.Name())
		payload, ok := got.Payload().(*transfer.RequestTransferAcceptancePayload)
		require.True(t, ok)
		require.NoError(t, receiver.SubmitTransferAcceptDecision(payload.TransferId, transfer.TransferDecline))
	case <-time.After(nodeTestTimeout):
		t.Fatal("forgotten peer did not trigger a fresh approval prompt")
	}
	require.Equal(t, transfer.TransferDeclined, nextTransferOutcome(t, receiveEvents).Outcome)

	require.NoError(t, sender.trustedPeersDocument.Write(&documents.TrustedPeersDocument{
		Peers: map[metadata.PeerId]documents.TrustedPeer{
			receiver.nodeId: {Fingerprint: hex.EncodeToString(make([]byte, 32))},
		},
	}))
	id, err := sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), filePath)
	var changed *security.PeerFingerprintChangedError
	require.ErrorAs(t, err, &changed)
	require.Equal(t, receiver.nodeId, changed.PeerId)
	require.ErrorContains(t, err, "fingerprint changed")
	require.Empty(t, id)
}

func TestSendFileReturnsSetupErrors(t *testing.T) {
	t.Parallel()

	receiver := newLoopbackTestNode(t, func(event.Event) error { return nil })
	sender := newLoopbackTestNode(t, func(event.Event) error { return nil })
	addr := receiver.addr.(*net.UDPAddr)
	missing := filepath.Join(t.TempDir(), "missing.txt")

	id, err := sender.SendFile(receiver.nodeId, addr, missing)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.ErrorContains(t, err, "open source file")
	require.Empty(t, id)

	id, err = sender.SendFile(sender.nodeId, addr, missing)
	require.ErrorContains(t, err, "unexpected peer ID")
	require.Empty(t, id)

	require.NoError(t, sender.transport.Close())
	id, err = sender.SendFile(receiver.nodeId, addr, missing)
	require.ErrorIs(t, err, quic.ErrTransportClosed)
	require.Empty(t, id)
}

func TestSendFileReturnsStreamAndRegistrationErrors(t *testing.T) {
	t.Parallel()

	generateErr := errors.New("generate transfer ID")
	for _, tc := range []struct {
		name       string
		maxStreams int64
	}{
		{name: "stream limit", maxStreams: 1},
		{name: "ID generation failure", maxStreams: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			peer := newBoundTestNode(t)
			config := peer.quicConfig.Clone()
			config.MaxIncomingStreams = tc.maxStreams
			listener, err := peer.transport.Listen(peer.serverTLS, config)
			require.NoError(t, err)
			t.Cleanup(func() { _ = listener.Close() })

			ctx, cancel := context.WithTimeout(context.Background(), nodeTestTimeout)
			defer cancel()

			authenticated := make(chan error, 1)
			go func() {
				conn, err := listener.Accept(ctx)
				if err != nil {
					authenticated <- err
					return
				}

				authStream, err := conn.AcceptStream(ctx)
				if err != nil {
					authenticated <- err
					return
				}

				var hello models.PeerHello
				if err := wire.ReadMessage(authStream, &hello); err != nil {
					authenticated <- err
					return
				}

				// Keep the authentication stream open so it consumes one stream slot.
				authenticated <- wire.WriteMessage(authStream, &models.PeerHello{
					PeerId:          peer.nodeId,
					ProtocolVersion: metadata.HelloProtocolVersion,
				})
			}()

			sender := newBoundTestNode(t)
			sender.sender.CleanUp()
			registrationAttempted := false
			sender.sender = transport.NewSender(
				sender.nodeId,
				sender.transport,
				func(ctx context.Context, request transfer.SendRequest, open transfer.OpenSendStreamFunc) (metadata.TransferId, error) {
					stream, complete, err := open(ctx, request)
					if err != nil {
						return "", err
					}
					registrationAttempted = true
					_ = stream.Close()
					complete(generateErr)
					return "", generateErr
				},
				func(*security.PeerIdentity) error { return nil },
				sender.logger,
			)
			require.NoError(t, sender.Start())

			id, err := sender.SendFile(peer.nodeId, peer.addr.(*net.UDPAddr), "unused.txt")
			require.Empty(t, id)
			if tc.maxStreams == 1 {
				var limitErr *quic.StreamLimitReachedError
				require.ErrorAs(t, err, &limitErr)
				require.False(t, registrationAttempted)
			} else {
				require.ErrorIs(t, err, generateErr)
				require.True(t, registrationAttempted)
			}

			select {
			case err := <-authenticated:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("peer did not finish authentication")
			}
		})
	}
}

func TestConcurrentSendFileReturnsDistinctIDsBeforeApproval(t *testing.T) {
	t.Parallel()

	requests := make(chan event.Event, 4)
	received := make(chan event.Event, 2)
	receiveProgress := make(map[metadata.TransferId][]*transfer.ProgressReportPayload)
	receiveStatuses := make(map[metadata.TransferId][]*transfer.TransferStatusChangedPayload)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		switch e.Name() {
		case transfer.ProgressReportEvtName:
			payload := e.Payload().(*transfer.ProgressReportPayload)
			receiveProgress[payload.TransferId] = append(receiveProgress[payload.TransferId], payload)
		case transfer.TransferStatusChangedEvtName:
			payload := e.Payload().(*transfer.TransferStatusChangedPayload)
			receiveStatuses[payload.TransferId] = append(receiveStatuses[payload.TransferId], payload)
		case transfer.TransferFinishedEvtName:
			received <- e
		default:
			requests <- e
		}
		return nil
	})
	sent := make(chan event.Event, 2)
	sendProgress := make(map[metadata.TransferId][]*transfer.ProgressReportPayload)
	sendStatuses := make(map[metadata.TransferId][]*transfer.TransferStatusChangedPayload)
	sender := newLoopbackTestNode(t, func(e event.Event) error {
		switch e.Name() {
		case transfer.ProgressReportEvtName:
			payload := e.Payload().(*transfer.ProgressReportPayload)
			sendProgress[payload.TransferId] = append(sendProgress[payload.TransferId], payload)
		case transfer.TransferStatusChangedEvtName:
			payload := e.Payload().(*transfer.TransferStatusChangedPayload)
			sendStatuses[payload.TransferId] = append(sendStatuses[payload.TransferId], payload)
		default:
			sent <- e
		}
		return nil
	})

	path := filepath.Join(t.TempDir(), "source.txt")
	require.NoError(t, os.WriteFile(path, []byte("hello"), 0600))

	type result struct {
		id  metadata.TransferId
		err error
	}

	results := make(chan result, 2)
	for range 2 {
		go func() {
			id, err := sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), path)
			results <- result{id: id, err: err}
		}()
	}

	ids := make(map[metadata.TransferId]struct{}, 2)
	for range 2 {
		select {
		case result := <-results:
			require.NoError(t, result.err)
			require.NotEmpty(t, result.id)
			ids[result.id] = struct{}{}
		case <-time.After(nodeTestTimeout):
			t.Fatal("send registration waited for transfer approval")
		}
	}
	require.Len(t, ids, 2)

	approvals := make([]metadata.TransferId, 0, 2)
	for range 2 {
		select {
		case e := <-requests:
			require.Equal(t, transfer.RequestTransferAcceptanceEvtName, e.Name())
			approvals = append(approvals, e.Payload().(*transfer.RequestTransferAcceptancePayload).TransferId)
		case <-time.After(nodeTestTimeout):
			t.Fatal("receiver did not request transfer approval")
		}
	}

	for _, id := range approvals {
		require.NoError(t, receiver.SubmitTransferAcceptDecision(id, transfer.TransferAccept))
	}

	for range 2 {
		select {
		case e := <-requests:
			require.Equal(t, transfer.RequestDownloadDestinationEvtName, e.Name())
			target := filepath.Join(t.TempDir(), "received.txt")
			require.NoError(t, receiver.SubmitDownloadDestination(e.Payload().(*transfer.RequestDownloadDestinationPayload).TransferId, target))
			require.Eventually(t, func() bool {
				data, err := os.ReadFile(target)
				return err == nil && string(data) == "hello"
			}, nodeTestTimeout, time.Millisecond)
		case <-time.After(nodeTestTimeout):
			t.Fatal("receiver did not request a download destination")
		}
	}

	finishedSendIDs := make([]metadata.TransferId, 0, 2)
	finishedReceiveIDs := make([]metadata.TransferId, 0, 2)
	for range 2 {
		finished := nextTransferOutcome(t, sent)
		require.Equal(t, transfer.TransferSucceeded, finished.Outcome)
		require.Equal(t, transfer.TransferSend, finished.Direction)
		require.Contains(t, ids, finished.TransferId)
		finishedSendIDs = append(finishedSendIDs, finished.TransferId)
		delete(ids, finished.TransferId)

		finished = nextTransferOutcome(t, received)
		require.Equal(t, transfer.TransferSucceeded, finished.Outcome)
		require.Equal(t, transfer.TransferReceive, finished.Direction)
		finishedReceiveIDs = append(finishedReceiveIDs, finished.TransferId)
	}

	sender.appEventManager.CleanUp()
	receiver.appEventManager.CleanUp()
	require.Empty(t, sent)
	require.Empty(t, received)
	require.Empty(t, requests)
	require.Len(t, sendProgress, 2)
	require.Len(t, sendStatuses, 2)
	require.Len(t, receiveProgress, 2)
	require.Len(t, receiveStatuses, 2)
	require.ElementsMatch(t, approvals, finishedReceiveIDs)
	for _, id := range finishedSendIDs {
		assertNodeProgress(t, sendProgress[id], id, transfer.TransferSend, 5)
		assertNodeTransferStatuses(t, sendStatuses[id], id, transfer.TransferSend, transfer.PendingStatus, transfer.ActiveStatus, transfer.SucceededStatus)
	}
	for _, id := range finishedReceiveIDs {
		assertNodeProgress(t, receiveProgress[id], id, transfer.TransferReceive, 5)
		assertNodeTransferStatuses(t, receiveStatuses[id], id, transfer.TransferReceive, transfer.PendingStatus, transfer.BlockedStatus, transfer.ActiveStatus, transfer.SucceededStatus)
	}
}

func TestTransferRejectsSourceChangedAfterChecksum(t *testing.T) {
	t.Parallel()

	received := make(chan event.Event, 4)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		if e.Name() != transfer.ProgressReportEvtName && e.Name() != transfer.TransferStatusChangedEvtName {
			received <- e
		}
		return nil
	})
	sent := make(chan event.Event, 4)
	sender := newLoopbackTestNode(t, func(e event.Event) error {
		if e.Name() != transfer.ProgressReportEvtName && e.Name() != transfer.TransferStatusChangedEvtName {
			sent <- e
		}
		return nil
	})

	source := filepath.Join(t.TempDir(), "source.txt")
	destination := filepath.Join(t.TempDir(), "received.txt")
	require.NoError(t, os.WriteFile(source, []byte("hello"), 0600))
	id, err := sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), source)
	require.NoError(t, err)

	request := nextAppEvent(t, received)
	require.Equal(t, transfer.RequestTransferAcceptanceEvtName, request.Name())
	approval := request.Payload().(*transfer.RequestTransferAcceptancePayload)
	// Keep the size and open file unchanged while altering the contents.
	require.NoError(t, os.WriteFile(source, []byte("world"), 0600))
	require.NoError(t, receiver.SubmitTransferAcceptDecision(approval.TransferId, transfer.TransferAccept))

	destinationRequest := nextAppEvent(t, received)
	require.Equal(t, transfer.RequestDownloadDestinationEvtName, destinationRequest.Name())
	require.NoError(t, receiver.SubmitDownloadDestination(approval.TransferId, destination))

	receiveOutcome := nextTransferOutcome(t, received)
	require.Equal(t, approval.TransferId, receiveOutcome.TransferId)
	require.Equal(t, transfer.TransferFailed, receiveOutcome.Outcome)
	require.NoFileExists(t, destination)

	sendOutcome := nextTransferOutcome(t, sent)
	require.Equal(t, id, sendOutcome.TransferId)
	require.Equal(t, transfer.TransferFailed, sendOutcome.Outcome)
}

func TestSendWaitsForReceiverCommit(t *testing.T) {
	t.Parallel()

	received := make(chan event.Event, 4)
	receiveStatuses := make(chan *transfer.TransferStatusChangedPayload, 6)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		if payload, ok := e.Payload().(*transfer.TransferStatusChangedPayload); ok {
			receiveStatuses <- payload
		} else if e.Name() != transfer.ProgressReportEvtName {
			received <- e
		}
		return nil
	})
	sent := make(chan event.Event, 4)
	statuses := make(chan *transfer.TransferStatusChangedPayload, 4)
	sender := newLoopbackTestNode(t, func(e event.Event) error {
		if payload, ok := e.Payload().(*transfer.TransferStatusChangedPayload); ok {
			statuses <- payload
		} else if e.Name() != transfer.ProgressReportEvtName {
			sent <- e
		}
		return nil
	})

	source := filepath.Join(t.TempDir(), "source.txt")
	destination := filepath.Join(t.TempDir(), "received.txt")
	require.NoError(t, os.WriteFile(source, []byte("hello"), 0600))
	require.NoError(t, os.WriteFile(destination, []byte("existing"), 0600))
	id, err := sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), source)
	require.NoError(t, err)

	request := nextAppEvent(t, received)
	require.Equal(t, transfer.RequestTransferAcceptanceEvtName, request.Name())
	approval := request.Payload().(*transfer.RequestTransferAcceptancePayload)
	require.NoError(t, receiver.SubmitTransferAcceptDecision(approval.TransferId, transfer.TransferAccept))
	require.Equal(t, transfer.RequestDownloadDestinationEvtName, nextAppEvent(t, received).Name())
	require.NoError(t, receiver.SubmitDownloadDestination(approval.TransferId, destination))
	require.Equal(t, transfer.ReceiveDuplicateFileNameEvtName, nextAppEvent(t, received).Name())
	for _, want := range []transfer.TransferStatus{transfer.PendingStatus, transfer.ActiveStatus} {
		select {
		case status := <-statuses:
			assertNodeTransferStatuses(t, []*transfer.TransferStatusChangedPayload{status}, id, transfer.TransferSend, want)
		case <-time.After(nodeTestTimeout):
			t.Fatal("sender did not publish expected status")
		}
	}

	for _, want := range []transfer.TransferStatus{transfer.PendingStatus, transfer.BlockedStatus, transfer.ActiveStatus, transfer.BlockedStatus} {
		select {
		case status := <-receiveStatuses:
			assertNodeTransferStatuses(t, []*transfer.TransferStatusChangedPayload{status}, approval.TransferId, transfer.TransferReceive, want)
		case <-time.After(nodeTestTimeout):
			t.Fatal("receiver did not publish expected status")
		}
	}

	// The sender must stay active while the receiver is waiting to commit.
	select {
	case <-sent:
		t.Fatal("sender finished before the receiver committed the file")
	case <-statuses:
		t.Fatal("sender left active status before the receiver committed the file")
	case <-time.After(50 * time.Millisecond):
	}
	require.NoError(t, receiver.SubmitDuplicatedDestinationHandling(approval.TransferId, file.WriteCommitReplace))
	receiveOutcome := nextTransferOutcome(t, received)
	require.Equal(t, transfer.TransferSucceeded, receiveOutcome.Outcome)
	for _, want := range []transfer.TransferStatus{transfer.ActiveStatus, transfer.SucceededStatus} {
		select {
		case status := <-receiveStatuses:
			assertNodeTransferStatuses(t, []*transfer.TransferStatusChangedPayload{status}, approval.TransferId, transfer.TransferReceive, want)
		case <-time.After(nodeTestTimeout):
			t.Fatal("receiver did not publish expected status")
		}
	}
	require.Empty(t, receiveStatuses)
	sendOutcome := nextTransferOutcome(t, sent)
	require.Equal(t, id, sendOutcome.TransferId)
	require.Equal(t, transfer.TransferSucceeded, sendOutcome.Outcome)
	select {
	case status := <-statuses:
		assertNodeTransferStatuses(t, []*transfer.TransferStatusChangedPayload{status}, id, transfer.TransferSend, transfer.SucceededStatus)
	case <-time.After(nodeTestTimeout):
		t.Fatal("sender did not publish succeeded status")
	}
	data, err := os.ReadFile(destination)
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
}

func TestOutgoingConnectionClosesAfterReceipt(t *testing.T) {
	t.Parallel()

	peer := newBoundTestNode(t)
	listener, err := peer.transport.Listen(peer.serverTLS, peer.quicConfig)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	outcomes := make(chan event.Event, 1)
	sender := newLoopbackTestNode(t, func(e event.Event) error {
		if e.Name() == transfer.TransferFinishedEvtName {
			outcomes <- e
		}
		return nil
	})
	source := filepath.Join(t.TempDir(), "source.txt")
	require.NoError(t, os.WriteFile(source, []byte("hello"), 0600))

	ctx, cancel := context.WithTimeout(context.Background(), nodeTestTimeout)
	defer cancel()
	registration := make(chan error, 1)
	go func() {
		_, err := sender.SendFile(peer.nodeId, peer.addr.(*net.UDPAddr), source)
		registration <- err
	}()

	conn, err := listener.Accept(ctx)
	require.NoError(t, err)
	authStream, err := conn.AcceptStream(ctx)
	require.NoError(t, err)
	deadline, _ := ctx.Deadline()
	require.NoError(t, authStream.SetDeadline(deadline))
	var hello models.PeerHello
	require.NoError(t, wire.ReadMessage(authStream, &hello))
	require.NoError(t, wire.WriteMessage(authStream, &models.PeerHello{
		PeerId:          peer.nodeId,
		ProtocolVersion: metadata.HelloProtocolVersion,
	}))
	require.NoError(t, authStream.Close())

	stream, err := conn.AcceptStream(ctx)
	require.NoError(t, err)
	require.NoError(t, stream.SetDeadline(deadline))
	var request transferModels.TransferRequest
	require.NoError(t, wire.ReadMessage(stream, &request))
	require.NoError(t, wire.WriteMessage(stream, &transferModels.TransferResponse{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Id:              request.GetId(),
		Accepted:        true,
	}))
	data, err := io.ReadAll(stream)
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
	require.NoError(t, conn.Context().Err())
	require.Empty(t, outcomes)

	require.NoError(t, wire.WriteMessage(stream, &transferModels.TransferReceipt{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Committed:       true,
	}))
	_ = stream.Close()
	select {
	case <-conn.Context().Done():
	case <-ctx.Done():
		t.Fatal("outgoing connection did not close after the receipt")
	}
	select {
	case err := <-registration:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("send registration did not finish")
	}
	require.Equal(t, transfer.TransferSucceeded, nextTransferOutcome(t, outcomes).Outcome)
}

func TestCanceledReceivePublishesOutcomeWithoutTimeoutAdvisory(t *testing.T) {
	t.Parallel()

	events := make(chan event.Event, 4)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		events <- e
		return nil
	})
	sender := newLoopbackTestNode(t, func(event.Event) error { return nil })

	path := filepath.Join(t.TempDir(), "source.txt")
	require.NoError(t, os.WriteFile(path, []byte("hello"), 0600))
	_, err := sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), path)
	require.NoError(t, err)

	pending := nextAppEvent(t, events)
	blocked := nextAppEvent(t, events)
	request := nextAppEvent(t, events)
	require.Equal(t, transfer.RequestTransferAcceptanceEvtName, request.Name())
	approval := request.Payload().(*transfer.RequestTransferAcceptancePayload)
	require.NoError(t, receiver.CancelReceive(approval.TransferId))

	finished, reports, statuses := collectTransferOutcome(t, events)
	require.Empty(t, reports)
	require.Equal(t, transfer.TransferStatusChangedEvtName, pending.Name())
	require.Equal(t, transfer.TransferStatusChangedEvtName, blocked.Name())
	statuses = append([]*transfer.TransferStatusChangedPayload{pending.Payload().(*transfer.TransferStatusChangedPayload), blocked.Payload().(*transfer.TransferStatusChangedPayload)}, statuses...)
	assertNodeTransferStatuses(t, statuses, approval.TransferId, transfer.TransferReceive, transfer.PendingStatus, transfer.BlockedStatus, transfer.CanceledStatus)
	require.Equal(t, approval.TransferId, finished.TransferId)
	require.Equal(t, transfer.TransferCanceled, finished.Outcome)
	require.Error(t, receiver.CancelReceive(approval.TransferId))

	receiver.appEventManager.CleanUp()
	require.Empty(t, events)
}

func TestCanceledSendDismissesReceiverApproval(t *testing.T) {
	t.Parallel()

	received := make(chan event.Event, 4)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		received <- e
		return nil
	})
	sent := make(chan event.Event, 4)
	sender := newLoopbackTestNode(t, func(e event.Event) error {
		sent <- e
		return nil
	})

	path := filepath.Join(t.TempDir(), "source.txt")
	require.NoError(t, os.WriteFile(path, []byte("hello"), 0600))
	id, err := sender.SendFile(receiver.nodeId, receiver.addr.(*net.UDPAddr), path)
	require.NoError(t, err)

	pending := nextAppEvent(t, received)
	blocked := nextAppEvent(t, received)
	request := nextAppEvent(t, received)
	require.Equal(t, transfer.RequestTransferAcceptanceEvtName, request.Name())
	approval := request.Payload().(*transfer.RequestTransferAcceptancePayload)
	require.Error(t, receiver.CancelSend(approval.TransferId))
	require.Error(t, sender.CancelReceive(id))
	require.NoError(t, sender.CancelSend(id))

	for _, want := range []transfer.TransferStatus{transfer.PendingStatus, transfer.CanceledStatus} {
		e := nextAppEvent(t, sent)
		require.Equal(t, transfer.TransferStatusChangedEvtName, e.Name())
		assertNodeTransferStatuses(t, []*transfer.TransferStatusChangedPayload{e.Payload().(*transfer.TransferStatusChangedPayload)}, id, transfer.TransferSend, want)
	}
	finished := nextTransferOutcome(t, sent)
	require.Equal(t, id, finished.TransferId)
	require.Equal(t, transfer.TransferCanceled, finished.Outcome)
	require.Equal(t, transfer.TransferSend, finished.Direction)
	require.Error(t, sender.CancelSend(id))

	receiveFinished, reports, statuses := collectTransferOutcome(t, received)
	finished = receiveFinished
	require.Empty(t, reports)
	require.Equal(t, transfer.TransferStatusChangedEvtName, pending.Name())
	require.Equal(t, transfer.TransferStatusChangedEvtName, blocked.Name())
	statuses = append([]*transfer.TransferStatusChangedPayload{pending.Payload().(*transfer.TransferStatusChangedPayload), blocked.Payload().(*transfer.TransferStatusChangedPayload)}, statuses...)
	assertNodeTransferStatuses(t, statuses, approval.TransferId, transfer.TransferReceive, transfer.PendingStatus, transfer.BlockedStatus, transfer.CanceledStatus)
	require.Equal(t, approval.TransferId, finished.TransferId)
	require.Equal(t, transfer.TransferCanceled, finished.Outcome)
	require.Equal(t, transfer.TransferReceive, finished.Direction)
	require.Error(t, receiver.CancelReceive(approval.TransferId))
	select {
	case <-approval.Done:
	default:
		t.Fatal("receiver approval is still active")
	}

	sender.appEventManager.CleanUp()
	receiver.appEventManager.CleanUp()
	require.Empty(t, sent)
	require.Empty(t, received)
}
