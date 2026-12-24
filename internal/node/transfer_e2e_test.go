package node

import (
	"airlink/internal/event"
	"airlink/internal/metadata"
	"airlink/internal/security/models"
	"airlink/internal/transfer"

	transferModels "airlink/internal/transfer/models"
	"airlink/internal/wire"
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/stretchr/testify/require"
)

func collectTransferOutcome(t *testing.T, events <-chan event.Event) (*transfer.TransferFinishedPayload, []*transfer.ProgressReportPayload, []*transfer.TransferStatusChangedPayload) {
	t.Helper()
	var reports []*transfer.ProgressReportPayload
	var statuses []*transfer.TransferStatusChangedPayload
	for {
		e := nextAppEvent(t, events)
		switch e.Name() {
		case transfer.ProgressReportEvtName:
			reports = append(reports, e.Payload().(*transfer.ProgressReportPayload))
		case transfer.TransferStatusChangedEvtName:
			statuses = append(statuses, e.Payload().(*transfer.TransferStatusChangedPayload))
		case transfer.TransferFinishedEvtName:
			return e.Payload().(*transfer.TransferFinishedPayload), reports, statuses
		default:
			t.Fatalf("unexpected transfer event %s", e.Name())
		}
	}
}

func assertNodeTransferStatuses(t *testing.T, statuses []*transfer.TransferStatusChangedPayload, id metadata.TransferId, direction metadata.TransferDirection, want ...transfer.TransferStatus) {
	t.Helper()
	require.Len(t, statuses, len(want))
	for i, status := range statuses {
		require.Equal(t, &transfer.TransferStatusChangedPayload{TransferId: id, Direction: direction, Status: want[i]}, status)
	}
}

func TestTransferFileContents(t *testing.T) {
	t.Parallel()

	received := make(chan event.Event, 128)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		received <- e
		return nil
	})
	sent := make(chan event.Event, 128)
	sender := newLoopbackTestNode(t, func(e event.Event) error {
		sent <- e
		return nil
	})

	binaryData := make([]byte, 256)
	for i := range binaryData {
		binaryData[i] = byte(i)
	}

	for _, tc := range []struct {
		name          string
		data          []byte
		requestInputs bool
		selectPeer    bool
	}{
		{name: "text", data: []byte("hello world\n")},
		{name: "requested inputs", data: []byte("hello world\n"), requestInputs: true},
		{name: "reselect file and select peer", data: []byte("reselected contents"), requestInputs: true, selectPeer: true},
		{name: "empty"},
		{name: "binary", data: binaryData},
		{name: "large binary", data: bytes.Repeat(binaryData, 32*1024+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "source.bin")
			destination := filepath.Join(t.TempDir(), "received.bin")
			require.NoError(t, os.WriteFile(source, tc.data, 0600))

			peerId, peerAddr, path := receiver.nodeId, receiver.addr.(*net.UDPAddr), source
			if tc.requestInputs {
				peerId, peerAddr, path = "", nil, ""
			}
			id, err := sender.SendFile(peerId, peerAddr, path)
			require.NoError(t, err)
			if tc.requestInputs {
				e := nextAppEvent(t, sent)
				require.Equal(t, transfer.TransferStatusChangedEvtName, e.Name())
				assertNodeTransferStatuses(t, []*transfer.TransferStatusChangedPayload{e.Payload().(*transfer.TransferStatusChangedPayload)}, id, metadata.TransferSend, transfer.DraftStatus)
				e = nextAppEvent(t, sent)
				require.Equal(t, transfer.RequestSendFilePathEvtName, e.Name())
				require.Equal(t, id, e.Payload().(*transfer.RequestSendFilePathPayload).TransferId)
				initialSource := source
				if tc.selectPeer {
					initialSource = filepath.Join(t.TempDir(), "original.bin")
					require.NoError(t, os.WriteFile(initialSource, []byte("original contents"), 0600))
				}
				require.NoError(t, sender.SubmitSendFilePath(id, initialSource))
				e = nextAppEvent(t, sent)
				require.Equal(t, transfer.RequestSendPeerAddrEvtName, e.Name())
				prompt := e.Payload().(*transfer.RequestSendPeerAddrPayload)
				require.Equal(t, id, prompt.TransferId)
				require.Equal(t, initialSource, prompt.FilePath)
				if tc.selectPeer {
					require.NoError(t, sender.UpdateSendFilePath(id, source))
					require.NoError(t, sender.SubmitSendPeer(id, receiver.nodeId, receiver.addr.(*net.UDPAddr)))
				} else {
					require.NoError(t, sender.SubmitSendPeerAddr(id, receiver.addr.(*net.UDPAddr)))
					e = nextAppEvent(t, sent)
					require.Equal(t, transfer.RequestSendPeerIdEvtName, e.Name())
					prompt := e.Payload().(*transfer.RequestSendPeerIdPayload)
					require.Equal(t, id, prompt.TransferId)
					require.Equal(t, source, prompt.FilePath)
					require.Equal(t, receiver.addr, prompt.PeerAddr)
					require.NoError(t, sender.SubmitSendPeerId(id, receiver.nodeId))
				}
			}
			pending := nextAppEvent(t, received)
			blocked := nextAppEvent(t, received)
			request := nextAppEvent(t, received)
			require.Equal(t, transfer.RequestTransferAcceptanceEvtName, request.Name())
			approval := request.Payload().(*transfer.RequestTransferAcceptancePayload)
			require.Equal(t, uint64(len(tc.data)), approval.FileSize)
			require.NoError(t, receiver.SubmitTransferAcceptDecision(approval.TransferId, transfer.TransferAccept))
			require.Equal(t, transfer.RequestDownloadDestinationEvtName, nextAppEvent(t, received).Name())
			require.NoError(t, receiver.SubmitDownloadDestination(approval.TransferId, destination))

			receiveOutcome, receiveReports, receiveStatuses := collectTransferOutcome(t, received)
			require.Equal(t, transfer.TransferStatusChangedEvtName, pending.Name())
			require.Equal(t, transfer.TransferStatusChangedEvtName, blocked.Name())
			receiveStatuses = append([]*transfer.TransferStatusChangedPayload{pending.Payload().(*transfer.TransferStatusChangedPayload), blocked.Payload().(*transfer.TransferStatusChangedPayload)}, receiveStatuses...)
			assertNodeTransferStatuses(t, receiveStatuses, approval.TransferId, metadata.TransferReceive, transfer.PendingStatus, transfer.BlockedStatus, transfer.ActiveStatus, transfer.SucceededStatus)
			require.Equal(t, approval.TransferId, receiveOutcome.TransferId)
			require.Equal(t, metadata.TransferSucceeded, receiveOutcome.Outcome)
			assertNodeProgress(t, receiveReports, approval.TransferId, metadata.TransferReceive, uint64(len(tc.data)))
			sendOutcome, sendReports, sendStatuses := collectTransferOutcome(t, sent)
			require.Equal(t, id, sendOutcome.TransferId)
			require.Equal(t, metadata.TransferSucceeded, sendOutcome.Outcome)
			assertNodeProgress(t, sendReports, id, metadata.TransferSend, uint64(len(tc.data)))
			assertNodeTransferStatuses(t, sendStatuses, id, metadata.TransferSend, transfer.PendingStatus, transfer.ActiveStatus, transfer.SucceededStatus)

			actual, err := os.ReadFile(destination)
			require.NoError(t, err)
			require.True(t, bytes.Equal(tc.data, actual), "received file contents differ")
			entries, err := os.ReadDir(filepath.Dir(destination))
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Empty(t, sent)
			require.Empty(t, received)
		})
	}
}

// openRawSendStream connects a raw QUIC peer to the receiver so tests can
// deliberately violate the file protocol or interrupt an active transfer.
func openRawSendStream(t *testing.T, peer, receiver *P2PNode, ctx context.Context) (*quic.Conn, *quic.Stream) {
	t.Helper()
	conn, err := peer.transport.Dial(ctx, receiver.addr, peer.clientTLS, peer.quicConfig)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseWithError(0, "test complete") })
	deadline, _ := ctx.Deadline()
	auth, err := conn.OpenStreamSync(ctx)
	require.NoError(t, err)
	require.NoError(t, auth.SetDeadline(deadline))
	require.NoError(t, wire.WriteMessage(auth, &models.PeerHello{
		PeerId: peer.nodeId, ProtocolVersion: metadata.HelloProtocolVersion,
	}))
	var hello models.PeerHello
	require.NoError(t, wire.ReadMessage(auth, &hello))
	require.Equal(t, receiver.nodeId, hello.GetPeerId())
	require.NoError(t, auth.Close())
	stream, err := conn.OpenStreamSync(ctx)
	require.NoError(t, err)
	require.NoError(t, stream.SetDeadline(deadline))
	return conn, stream
}

func TestReceiveAbortsWhenPeerDisconnectsMidTransfer(t *testing.T) {
	t.Parallel()

	events := make(chan event.Event, 16)
	receiver := newLoopbackTestNode(t, func(e event.Event) error {
		events <- e
		return nil
	})
	peer := newBoundTestNode(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*nodeTestTimeout)
	defer cancel()
	conn, stream := openRawSendStream(t, peer, receiver, ctx)

	const total = 256 * 1024
	const partial = 64 * 1024
	data := bytes.Repeat([]byte{0xAB}, total)
	checksum := sha256.Sum256(data)
	require.NoError(t, wire.WriteMessage(stream, &transferModels.TransferRequest{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Id:              "interrupted-request",
		Filename:        "interrupted.bin",
		FileSize:        uint64(len(data)),
		Sha256:          checksum[:],
	}))

	pending := nextAppEvent(t, events)
	blocked := nextAppEvent(t, events)
	e := nextAppEvent(t, events)
	require.Equal(t, transfer.RequestTransferAcceptanceEvtName, e.Name())
	approval := e.Payload().(*transfer.RequestTransferAcceptancePayload)
	require.NoError(t, receiver.SubmitTransferAcceptDecision(approval.TransferId, transfer.TransferAccept))
	require.Equal(t, transfer.RequestDownloadDestinationEvtName, nextAppEvent(t, events).Name())
	destination := filepath.Join(t.TempDir(), "interrupted.bin")
	require.NoError(t, receiver.SubmitDownloadDestination(approval.TransferId, destination))
	var response transferModels.TransferResponse
	require.NoError(t, wire.ReadMessage(stream, &response))
	require.True(t, response.GetAccepted())
	_, err := stream.Write(data[:partial])
	require.NoError(t, err)

	// Wait until the bytes really reached the staged file before losing the connection.
	require.Eventually(t, func() bool {
		entries, err := os.ReadDir(filepath.Dir(destination))
		if err != nil || len(entries) != 1 {
			return false
		}
		info, err := entries[0].Info()
		return err == nil && info.Size() == partial
	}, nodeTestTimeout, time.Millisecond)
	require.NoError(t, conn.CloseWithError(0, "test sender disconnected"))

	finished, reports, statuses := collectTransferOutcome(t, events)
	require.Equal(t, transfer.TransferStatusChangedEvtName, pending.Name())
	require.Equal(t, transfer.TransferStatusChangedEvtName, blocked.Name())
	statuses = append([]*transfer.TransferStatusChangedPayload{pending.Payload().(*transfer.TransferStatusChangedPayload), blocked.Payload().(*transfer.TransferStatusChangedPayload)}, statuses...)
	assertNodeTransferStatuses(t, statuses, approval.TransferId, metadata.TransferReceive, transfer.PendingStatus, transfer.BlockedStatus, transfer.ActiveStatus, transfer.FailedStatus)
	require.Equal(t, metadata.TransferFailed, finished.Outcome)
	require.Equal(t, approval.TransferId, finished.TransferId)
	require.Equal(t, metadata.TransferReceive, finished.Direction)
	require.GreaterOrEqual(t, len(reports), 2)
	require.Zero(t, reports[0].BytesProcessed)
	require.EqualValues(t, partial, reports[len(reports)-1].BytesProcessed)
	require.EqualValues(t, total, reports[len(reports)-1].TotalBytes)
	require.NoFileExists(t, destination)
	entries, err := os.ReadDir(filepath.Dir(destination))
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestSendFailsWhenPeerDisconnectsMidTransfer(t *testing.T) {
	t.Parallel()

	peer := newBoundTestNode(t)
	config := peer.quicConfig.Clone()
	config.InitialStreamReceiveWindow = 64 * 1024
	config.MaxStreamReceiveWindow = config.InitialStreamReceiveWindow
	config.InitialConnectionReceiveWindow = 128 * 1024
	config.MaxConnectionReceiveWindow = config.InitialConnectionReceiveWindow
	listener, err := peer.transport.Listen(peer.serverTLS, config)
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	events := make(chan event.Event, 32)
	sender := newLoopbackTestNode(t, func(e event.Event) error {
		events <- e
		return nil
	})
	data := bytes.Repeat([]byte{0xCD}, 2*1024*1024)
	source := filepath.Join(t.TempDir(), "source.bin")
	require.NoError(t, os.WriteFile(source, data, 0600))
	ctx, cancel := context.WithTimeout(context.Background(), 5*nodeTestTimeout)
	defer cancel()

	type sendRegistration struct {
		id  metadata.TransferId
		err error
	}
	registered := make(chan sendRegistration, 1)
	go func() {
		id, err := sender.SendFile(peer.nodeId, peer.addr.(*net.UDPAddr), source)
		registered <- sendRegistration{id, err}
	}()
	conn, err := listener.Accept(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.CloseWithError(0, "test complete") })
	deadline, _ := ctx.Deadline()
	auth, err := conn.AcceptStream(ctx)
	require.NoError(t, err)
	require.NoError(t, auth.SetDeadline(deadline))
	var hello models.PeerHello
	require.NoError(t, wire.ReadMessage(auth, &hello))
	require.NoError(t, wire.WriteMessage(auth, &models.PeerHello{
		PeerId: peer.nodeId, ProtocolVersion: metadata.HelloProtocolVersion,
	}))
	require.NoError(t, auth.Close())
	stream, err := conn.AcceptStream(ctx)
	require.NoError(t, err)
	require.NoError(t, stream.SetDeadline(deadline))
	var request transferModels.TransferRequest
	require.NoError(t, wire.ReadMessage(stream, &request))
	require.EqualValues(t, len(data), request.GetFileSize())
	require.NoError(t, wire.WriteMessage(stream, &transferModels.TransferResponse{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Id:              request.GetId(), Accepted: true,
	}))
	partial := make([]byte, 4096)
	_, err = io.ReadFull(stream, partial)
	require.NoError(t, err)
	require.Equal(t, data[:len(partial)], partial)
	require.NoError(t, conn.CloseWithError(0, "test receiver disconnected"))
	select {
	case registration := <-registered:
		require.NoError(t, registration.err)
		finished, reports, statuses := collectTransferOutcome(t, events)
		require.Equal(t, registration.id, finished.TransferId)
		require.Equal(t, metadata.TransferFailed, finished.Outcome)
		require.Equal(t, metadata.TransferSend, finished.Direction)
		assertNodeTransferStatuses(t, statuses, registration.id, metadata.TransferSend, transfer.PendingStatus, transfer.ActiveStatus, transfer.FailedStatus)
		require.GreaterOrEqual(t, len(reports), 2)
		require.Zero(t, reports[0].BytesProcessed)
		require.Less(t, reports[len(reports)-1].BytesProcessed, uint64(len(data)))
	case <-ctx.Done():
		t.Fatal("sender did not register the transfer")
	}
}

func TestReceiverRejectsInvalidTransferMetadata(t *testing.T) {
	t.Parallel()

	checksum := sha256.Sum256([]byte("hello"))
	for _, tc := range []struct {
		name     string
		version  uint32
		checksum []byte
	}{
		{name: "missing version", checksum: checksum[:]},
		{name: "unsupported version", version: metadata.TransferProtocolVersion + 1, checksum: checksum[:]},
		{name: "missing checksum", version: metadata.TransferProtocolVersion},
		{name: "invalid checksum length", version: metadata.TransferProtocolVersion, checksum: []byte{1, 2, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			events := make(chan event.Event, 8)
			receiver := newLoopbackTestNode(t, func(e event.Event) error {
				events <- e
				return nil
			})
			peer := newBoundTestNode(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*nodeTestTimeout)
			defer cancel()
			_, stream := openRawSendStream(t, peer, receiver, ctx)
			require.NoError(t, wire.WriteMessage(stream, &transferModels.TransferRequest{
				ProtocolVersion: tc.version,
				Id:              "invalid-request", Filename: "hello.txt", FileSize: 5,
				Sha256: tc.checksum,
			}))
			require.NoError(t, stream.Close())
			var response transferModels.TransferResponse
			require.Error(t, wire.ReadMessage(stream, &response))
			finished, reports, statuses := collectTransferOutcome(t, events)
			require.Empty(t, reports)
			assertNodeTransferStatuses(t, statuses, finished.TransferId, metadata.TransferReceive, transfer.PendingStatus, transfer.FailedStatus)
			require.Equal(t, metadata.TransferFailed, finished.Outcome)
			require.Equal(t, metadata.TransferReceive, finished.Direction)
			require.Empty(t, events)
		})
	}
}
