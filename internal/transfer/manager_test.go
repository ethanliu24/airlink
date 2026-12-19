package transfer

import (
	"airlink/internal/documents"
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/security"
	"airlink/internal/storage"
	"airlink/internal/transfer/models"
	"airlink/internal/wire"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testManagerSettings(t *testing.T) *storage.Document[documents.SettingsDocument] {
	t.Helper()
	settings, err := documents.OpenSettingsDocument(t.TempDir())
	require.NoError(t, err)
	return settings
}

func waitForManagerChannel(
	t *testing.T,
	ch <-chan struct{},
	resource string,
) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s to close", resource)
	}
}

func TestManagerRegister(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		existingIDs   []string
		generatedIDs  []string
		generateErr   error
		expectedID    string
		expectedCalls int
		expectedErr   error
	}{
		{
			name:          "successful registration",
			generatedIDs:  []string{"new-id"},
			expectedID:    "new-id",
			expectedCalls: 1,
		},
		{
			name:          "retry after ID collision",
			existingIDs:   []string{"existing-id"},
			generatedIDs:  []string{"existing-id", "new-id"},
			expectedID:    "new-id",
			expectedCalls: 2,
		},
		{
			name:          "ID generation error",
			generateErr:   errors.New("ID generation failed"),
			expectedCalls: 1,
			expectedErr:   errors.New("ID generation failed"),
		},
		{
			name:        "exhausted retries",
			existingIDs: []string{"existing-id"},
			generatedIDs: []string{
				"existing-id",
				"existing-id",
				"existing-id",
			},
			expectedCalls: idGenRetryTimes,
			expectedErr: errors.New(
				"manager receive transfer id generation max retries reached - impossible!",
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var transferUnderTest = &send{}

			existing := make(map[string]transfer)

			for _, id := range tt.existingIDs {
				existing[id] = nil
			}

			calls := 0

			manager := &Manager{
				transfers: existing,
				ctx:       context.Background(),
				generateID: func() (string, error) {
					calls++

					if tt.generateErr != nil {
						return "", tt.generateErr
					}

					if calls > len(tt.generatedIDs) {
						return "", errors.New("unexpected ID generation call")
					}

					return tt.generatedIDs[calls-1], nil
				},
			}

			id, err := manager.register(context.Background(), transferUnderTest)

			assert.Equal(t, tt.expectedCalls, calls)

			if tt.expectedErr != nil {
				require.Error(t, err)
				assert.Empty(t, id)

				if tt.name == "ID generation error" {
					assert.ErrorIs(t, err, tt.generateErr)
				} else {
					assert.Contains(t, err.Error(), tt.expectedErr.Error())
				}

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.expectedID, id)

			manager.mu.Lock()
			registeredTransfer, exists := manager.transfers[id]
			manager.mu.Unlock()

			assert.True(t, exists)
			assert.Equal(t, transferUnderTest, registeredTransfer)
		})
	}

	for _, transferUnderTest := range []transfer{
		&send{},
		&receive{},
	} {
		t.Run("sets transfer id after registration", func(t *testing.T) {
			manager := &Manager{
				transfers: make(map[string]transfer),
				ctx:       context.Background(),
				generateID: func() (string, error) {
					return "test", nil
				},
			}

			id, err := manager.register(context.Background(), transferUnderTest)
			transferId := transferUnderTest.getId()

			require.NoError(t, err)
			require.NotNil(t, transferId)

			assert.Equal(t, "test", id)
			assert.Equal(t, "test", transferId)
		})
	}
}

func TestManagerSend(t *testing.T) {
	t.Parallel()

	t.Run("successful send", func(t *testing.T) {
		t.Parallel()

		const (
			filename = "test.txt"
			data     = "hello world"
			id       = "transfer-123"
		)

		reader, err := newMockReader(data)
		require.NoError(t, err)

		mockFile := reader.(*mockReader)

		readerClosed := make(chan struct{})
		var readerCloseCount atomic.Int32
		var readerCloseOnce sync.Once

		mockFile.closeFunc = func() error {
			if readerCloseCount.Add(1) == 1 {
				readerCloseOnce.Do(func() {
					close(readerClosed)
				})
			}
			return nil
		}

		var response bytes.Buffer
		require.NoError(t, wire.WriteMessage(&response, &models.TransferResponse{
			ProtocolVersion: metadata.TransferProtocolVersion,
			Accepted:        true,
		}))
		require.NoError(t, wire.WriteMessage(&response, &models.TransferReceipt{ProtocolVersion: metadata.TransferProtocolVersion, Committed: true}))

		var written bytes.Buffer

		streamClosed := make(chan struct{})
		var streamCloseCount atomic.Int32
		var streamCloseOnce sync.Once

		stream := &mockStream{
			readFunc:  bytes.NewReader(response.Bytes()).Read,
			writeFunc: written.Write,
			closeFunc: func() error {
				if streamCloseCount.Add(1) == 1 {
					streamCloseOnce.Do(func() {
						close(streamClosed)
					})
				}
				return nil
			},
		}

		nodeEvents := make(chan event.Event, 2)
		var progressEvents []event.Event
		manager := &Manager{
			transfers:  make(map[string]transfer),
			ctx:        context.Background(),
			addr:       testAddr(),
			senderName: "Kitchen PC",
			openReader: func(gotFilename string) (file.Reader, error) {
				assert.Equal(t, filename, gotFilename)
				return reader, nil
			},
			generateID: func() (string, error) {
				return id, nil
			},
			emitAppEvent: func(e event.Event) error {
				progressEvents = append(progressEvents, e)
				return nil
			},
			emitNodeEvent: func(e event.Event) error {
				nodeEvents <- e
				return nil
			},
		}

		completion := make(chan error, 1)
		gotID, err := manager.Send(context.Background(), stream, filename, func(err error) {
			assert.EqualValues(t, 1, streamCloseCount.Load())
			assert.EqualValues(t, 1, readerCloseCount.Load())
			completion <- err
		})

		require.NoError(t, err)
		assert.Equal(t, id, string(gotID))

		completed := waitForReceiveEvent(t, nodeEvents)
		require.Len(t, completion, 1)
		require.NoError(t, <-completion)
		assert.Equal(t, SendTransferCompletedEvtName, completed.Name())
		assert.Equal(t, &SendTransferCompletedPayload{
			TransferId: gotID,
			Result:     &SendResult{Accepted: true},
		}, completed.Payload())
		assertProgressReports(t, progressEvents, gotID, TransferSend, uint64(len(data)), uint64(len(data)))
		assert.Empty(t, nodeEvents)
		_, registered := manager.getTransfer(id)
		require.False(t, registered)

		waitForManagerChannel(t, readerClosed, "reader")
		waitForManagerChannel(t, streamClosed, "stream")

		assert.EqualValues(t, 1, readerCloseCount.Load())
		assert.EqualValues(t, 1, streamCloseCount.Load())

		out := bytes.NewReader(written.Bytes())
		request := &models.TransferRequest{}

		require.NoError(t, wire.ReadMessage(out, request))

		assert.Equal(t, "Kitchen PC", request.GetSenderName())
		assert.Equal(t, uint32(metadata.TransferProtocolVersion), request.GetProtocolVersion())
		assert.Equal(t, "report.txt", request.GetFilename())
		assert.Equal(t, uint64(len(data)), request.GetFileSize())
		assert.NotEmpty(t, request.GetMime())

		fileData, err := io.ReadAll(out)
		require.NoError(t, err)
		assert.Equal(t, data, string(fileData))
	})

	t.Run("reader opening error closes stream", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("reader failed")

		streamClosed := make(chan struct{})
		var streamCloseCount atomic.Int32
		var streamCloseOnce sync.Once

		stream := &mockStream{
			closeFunc: func() error {
				if streamCloseCount.Add(1) == 1 {
					streamCloseOnce.Do(func() {
						close(streamClosed)
					})
				}
				return nil
			},
		}

		var generateIDCalls atomic.Int32

		manager := &Manager{
			transfers: make(map[string]transfer),
			ctx:       context.Background(),
			openReader: func(string) (file.Reader, error) {
				return nil, expectedErr
			},
			generateID: func() (string, error) {
				generateIDCalls.Add(1)
				return "unexpected-id", nil
			},
		}

		completion := make(chan error, 1)
		id, err := manager.Send(context.Background(), stream, "test.txt", func(err error) {
			completion <- err
		})

		require.ErrorIs(t, err, expectedErr)
		assert.Empty(t, id)
		assert.Zero(t, generateIDCalls.Load())
		assert.Empty(t, completion)

		waitForManagerChannel(t, streamClosed, "stream")
		assert.EqualValues(t, 1, streamCloseCount.Load())

		manager.mu.Lock()
		assert.Empty(t, manager.transfers)
		manager.mu.Unlock()
	})

	t.Run("registration error closes reader and stream", func(t *testing.T) {
		t.Parallel()

		generateErr := errors.New("ID generation failed")

		reader, err := newMockReader("hello world")
		require.NoError(t, err)

		mockFile := reader.(*mockReader)

		readerClosed := make(chan struct{})
		var readerCloseCount atomic.Int32
		var readerCloseOnce sync.Once

		mockFile.closeFunc = func() error {
			if readerCloseCount.Add(1) == 1 {
				readerCloseOnce.Do(func() {
					close(readerClosed)
				})
			}
			return nil
		}

		streamClosed := make(chan struct{})
		var streamCloseCount atomic.Int32
		var streamCloseOnce sync.Once

		stream := &mockStream{
			closeFunc: func() error {
				if streamCloseCount.Add(1) == 1 {
					streamCloseOnce.Do(func() {
						close(streamClosed)
					})
				}
				return nil
			},
		}

		manager := &Manager{
			transfers: make(map[string]transfer),
			ctx:       context.Background(),
			openReader: func(string) (file.Reader, error) {
				return reader, nil
			},
			generateID: func() (string, error) {
				return "", generateErr
			},
		}

		id, err := manager.Send(context.Background(), stream, "test.txt", nil)

		require.ErrorIs(t, err, generateErr)
		require.ErrorContains(t, err, "register send transfer")
		assert.Empty(t, id)

		waitForManagerChannel(t, readerClosed, "reader")
		waitForManagerChannel(t, streamClosed, "stream")

		assert.EqualValues(t, 1, readerCloseCount.Load())
		assert.EqualValues(t, 1, streamCloseCount.Load())

		manager.mu.Lock()
		assert.Empty(t, manager.transfers)
		manager.mu.Unlock()
	})

	t.Run("setup canceled while opening the reader", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		reader, err := newMockReader("hello")
		require.NoError(t, err)

		readerClosed, streamClosed := false, false
		reader.(*mockReader).closeFunc = func() error {
			readerClosed = true
			return nil
		}
		stream := &mockStream{
			closeFunc: func() error {
				streamClosed = true
				return nil
			},
		}

		manager := &Manager{
			transfers: make(map[string]transfer),
			ctx:       context.Background(),
			openReader: func(string) (file.Reader, error) {
				cancel()
				return reader, nil
			},
			generateID: func() (string, error) { return "unused-id", nil },
		}

		id, err := manager.Send(ctx, stream, "test.txt", nil)
		require.ErrorIs(t, err, context.Canceled)
		require.Empty(t, id)
		require.Empty(t, manager.transfers)
		require.True(t, readerClosed)
		require.True(t, streamClosed)
	})
}

func TestManagerReceive(t *testing.T) {
	t.Parallel()

	untrusted := func(*security.PeerIdentity) (bool, error) { return false, nil }

	t.Run("successful registration starts transfer", func(t *testing.T) {
		t.Parallel()

		const id = "transfer-123"

		readErr := errors.New("mock stream read failed")
		readStarted := make(chan struct{})
		streamClosed := make(chan struct{})
		nodeEvents := make(chan event.Event, 2)

		var (
			readOnce         sync.Once
			closeOnce        sync.Once
			streamCloseCount atomic.Int32
		)

		stream := &mockStream{
			readFunc: func([]byte) (int, error) {
				readOnce.Do(func() {
					close(readStarted)
				})
				return 0, readErr
			},
			writeFunc: func(data []byte) (int, error) {
				return len(data), nil
			},
			closeFunc: func() error {
				streamCloseCount.Add(1)
				closeOnce.Do(func() {
					close(streamClosed)
				})
				return nil
			},
		}

		manager := &Manager{
			transfers:     make(map[string]transfer),
			ctx:           context.Background(),
			peerIsTrusted: untrusted,
			settings:      testManagerSettings(t),
			generateID: func() (string, error) {
				return id, nil
			},
			emitNodeEvent: func(e event.Event) error {
				nodeEvents <- e
				return nil
			},
		}

		gotID, err := manager.Receive(stream, nil)

		require.NoError(t, err)
		assert.Equal(t, TransferId(id), gotID)

		waitForManagerChannel(t, readStarted, "transfer read")
		waitForManagerChannel(t, streamClosed, "stream")

		assert.EqualValues(t, 1, streamCloseCount.Load())
		completed := waitForReceiveEvent(t, nodeEvents)
		assert.Equal(t, ReceiveTransferCompletedEvtName, completed.Name())
		payload, ok := completed.Payload().(*ReceiveTransferCompletedPayload)
		require.True(t, ok)
		assert.Equal(t, gotID, payload.TransferId)
		assert.Nil(t, payload.Peer)
		result, ok := payload.Result.(*ReceiveResult)
		require.True(t, ok)
		assert.ErrorIs(t, result.Err, readErr)
		assert.Nil(t, result.Response)
		assert.Empty(t, nodeEvents)
		_, registered := manager.getTransfer(id)
		require.False(t, registered)
	})

	t.Run("registration error closes stream", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("ID generation failed")

		streamClosed := make(chan struct{})

		var (
			streamCloseCount atomic.Int32
			closeOnce        sync.Once
			readCalled       atomic.Bool
		)

		stream := &mockStream{
			readFunc: func([]byte) (int, error) {
				readCalled.Store(true)
				return 0, io.EOF
			},
			writeFunc: func(data []byte) (int, error) {
				return len(data), nil
			},
			closeFunc: func() error {
				streamCloseCount.Add(1)
				closeOnce.Do(func() {
					close(streamClosed)
				})
				return nil
			},
		}

		manager := &Manager{
			transfers:     make(map[string]transfer),
			ctx:           context.Background(),
			peerIsTrusted: untrusted,
			settings:      testManagerSettings(t),
			generateID: func() (string, error) {
				return "", expectedErr
			},
		}

		id, err := manager.Receive(stream, nil)

		require.ErrorIs(t, err, expectedErr)
		assert.Empty(t, id)

		waitForManagerChannel(t, streamClosed, "stream")

		assert.EqualValues(t, 1, streamCloseCount.Load())
		assert.False(t, readCalled.Load(), "transfer should not have started")

		manager.mu.Lock()
		assert.Empty(t, manager.transfers)
		manager.mu.Unlock()
	})

	t.Run("trust error aborts before starting the transfer", func(t *testing.T) {
		t.Parallel()

		trustErr := errors.New("read trusted peers failed")
		aborted, closed := false, false
		stream := &mockStream{
			readFunc: func([]byte) (int, error) {
				t.Error("read an unverified stream")
				return 0, io.EOF
			},
			abortFunc: func() { aborted = true },
			closeFunc: func() error { closed = true; return nil },
		}
		manager := &Manager{
			peerIsTrusted: func(*security.PeerIdentity) (bool, error) { return true, trustErr },
			generateID: func() (string, error) {
				t.Fatal("registered an unverified transfer")
				return "", nil
			},
		}
		id, err := manager.Receive(stream, nil)
		require.ErrorIs(t, err, trustErr)
		assert.Empty(t, id)
		assert.True(t, aborted)
		assert.True(t, closed)
	})
	t.Run("settings error aborts before starting the transfer", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		settings, err := documents.OpenSettingsDocument(dir)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, metadata.SettingsDocumentName), []byte("invalid JSON"), 0600))

		aborted, closed := false, false
		stream := &mockStream{
			readFunc: func([]byte) (int, error) {
				t.Error("read a stream with invalid settings")
				return 0, io.EOF
			},
			abortFunc: func() { aborted = true },
			closeFunc: func() error { closed = true; return nil },
		}
		manager := &Manager{
			peerIsTrusted: func(*security.PeerIdentity) (bool, error) { return true, nil },
			settings:      settings,
			generateID: func() (string, error) {
				t.Fatal("registered a transfer with invalid settings")
				return "", nil
			},
		}

		id, err := manager.Receive(stream, nil)
		require.ErrorContains(t, err, "decode JSON document")
		assert.Empty(t, id)
		assert.True(t, aborted)
		assert.True(t, closed)
	})
}

func TestManagerCancelSend(t *testing.T) {
	t.Parallel()

	for _, sending := range []bool{false, true} {
		name := "waiting for approval"
		if sending {
			name = "sending file data"
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data := bytes.Repeat([]byte("x"), metadata.TransferSendBufferBytes+1)
			reader := newSendTestReader("hello.txt", data)
			stream, state := newSendTestStream()
			state.readStarted = make(chan struct{})
			state.blockRead = !sending
			blocked := state.readStarted
			if sending {
				state.readFrom = newSendTestResponseReader(t, &models.TransferResponse{ProtocolVersion: metadata.TransferProtocolVersion, Accepted: true})
				// The request uses two writes, followed by the first file chunk.
				state.blockWriteAt = 4
				state.writeStarted = make(chan struct{})
				blocked = state.writeStarted
			}

			nodeEvents := make(chan event.Event, 2)
			var progressEvents []event.Event
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := &Manager{
				transfers: make(map[string]transfer),
				ctx:       ctx,
				addr:      testAddr(),
				openReader: func(string) (file.Reader, error) {
					return reader, nil
				},
				generateID: generateTransferId,
				emitAppEvent: func(e event.Event) error {
					progressEvents = append(progressEvents, e)
					return nil
				},
				emitNodeEvent: func(e event.Event) error {
					nodeEvents <- e
					return nil
				},
			}

			completion := make(chan error, 1)
			id, err := manager.Send(context.Background(), stream, "hello.txt", func(err error) {
				completion <- err
			})
			require.NoError(t, err)
			waitForManagerChannel(t, blocked, "blocked send")
			require.NoError(t, manager.CancelSend(id))

			completed := waitForReceiveEvent(t, nodeEvents)
			require.Len(t, completion, 1)
			require.ErrorIs(t, <-completion, context.Canceled)
			require.Equal(t, SendTransferCompletedEvtName, completed.Name())
			payload := completed.Payload().(*SendTransferCompletedPayload)
			require.Equal(t, id, payload.TransferId)
			result := payload.Result.(*SendResult)
			require.ErrorIs(t, result.Err, context.Canceled)
			require.Equal(t, sending, result.Accepted)
			require.NoError(t, ctx.Err())
			require.Error(t, manager.CancelSend(id))
			require.Empty(t, nodeEvents)
			if sending {
				assertProgressReports(t, progressEvents, id, TransferSend, uint64(len(data)), uint64(metadata.TransferSendBufferBytes))
			} else {
				assert.Empty(t, progressEvents)
			}

			_, abortCalls, closeCalls, _ := state.stats()
			require.Equal(t, 1, abortCalls)
			require.Equal(t, 1, closeCalls)
			require.Equal(t, 1, reader.closeCalls)
		})
	}
}

func TestManagerSendReportsUnsuccessfulCompletion(t *testing.T) {
	t.Parallel()

	rejectReason := "declined"
	for _, tc := range []struct {
		name     string
		response *models.TransferResponse
	}{
		{name: "rejected", response: &models.TransferResponse{ProtocolVersion: metadata.TransferProtocolVersion, RejectReason: &rejectReason}},
		{name: "missing response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var response bytes.Buffer
			if tc.response != nil {
				require.NoError(t, wire.WriteMessage(&response, tc.response))
			}
			stream := &mockStream{readFunc: response.Read, writeFunc: io.Discard.Write}
			nodeEvents := make(chan event.Event, 2)
			var progressEvents []event.Event
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := NewManager(
				testAddr(),
				testSenderName,
				newMockReader,
				func(e event.Event) error {
					progressEvents = append(progressEvents, e)
					return nil
				},
				func(e event.Event) error {
					nodeEvents <- e
					return nil
				},
				nil,
				testManagerSettings(t),
				ctx,
				cancel,
				nil,
			)

			id, err := manager.Send(context.Background(), stream, "test.txt", nil)
			require.NoError(t, err)

			completed := waitForReceiveEvent(t, nodeEvents)
			_, registered := manager.getTransfer(id)
			require.False(t, registered)

			assert.Equal(t, SendTransferCompletedEvtName, completed.Name())
			payload, ok := completed.Payload().(*SendTransferCompletedPayload)
			require.True(t, ok)
			assert.Equal(t, id, payload.TransferId)
			result, ok := payload.Result.(*SendResult)
			require.True(t, ok)
			assert.False(t, result.Accepted)
			if tc.response == nil {
				assert.ErrorIs(t, result.Err, io.EOF)
				assert.Nil(t, result.RejectReason)
			} else {
				assert.NoError(t, result.Err)
				require.NotNil(t, result.RejectReason)
				assert.Equal(t, rejectReason, *result.RejectReason)
			}
			assert.Empty(t, nodeEvents)
			assert.Empty(t, progressEvents)
		})
	}
}

func TestManagerReceiveCompletion(t *testing.T) {
	t.Parallel()

	const fileData = "hello world"
	for _, tc := range []struct {
		name              string
		decision          TransferAcceptDecision
		accepted          bool
		data              string
		trusted           bool
		disableAutoAccept bool
		autoDownload      bool
		missingDefaultDir bool
		invalidDefaultDir bool
		duplicate         file.WriterCommitMode
		duplicateAction   file.WriterCommitMode
		existingFile      bool
	}{
		{name: "accept once", decision: TransferAccept, accepted: true, data: fileData},
		{name: "accept and trust", decision: TransferAcceptAndTrust, accepted: true, data: fileData},
		{name: "unknown peer prompts for approval", decision: TransferDecline, data: fileData},
		{name: "accept and trust with truncated file", decision: TransferAcceptAndTrust, accepted: true, data: "hello"},
		{name: "untrusted peer with auto-accept disabled", decision: TransferDecline, data: fileData, disableAutoAccept: true},
		{name: "trusted peer with auto-accept disabled can decline", decision: TransferDecline, data: fileData, trusted: true, disableAutoAccept: true},
		{name: "trusted peer with auto-accept disabled can accept", decision: TransferAccept, accepted: true, data: fileData, trusted: true, disableAutoAccept: true},
		{name: "auto-download to configured directory", decision: TransferAccept, accepted: true, data: fileData, trusted: true, autoDownload: true},
		{name: "auto-download creates missing directory", decision: TransferAccept, accepted: true, data: fileData, trusted: true, autoDownload: true, missingDefaultDir: true},
		{name: "auto-download fails when directory is a file", decision: TransferAccept, accepted: true, data: fileData, trusted: true, autoDownload: true, invalidDefaultDir: true},
		{name: "auto-accepted trusted peer", decision: TransferAccept, accepted: true, data: fileData, trusted: true},
		{name: "replace duplicate", decision: TransferAccept, accepted: true, data: fileData, trusted: true, duplicate: file.WriteCommitReplace},
		{name: "abort duplicate", decision: TransferAccept, accepted: true, data: fileData, trusted: true, duplicate: file.WriteCommitAbort},
		{name: "replace setting overwrites a duplicate without prompting", decision: TransferAccept, accepted: true, data: fileData, trusted: true, duplicateAction: file.WriteCommitReplace, existingFile: true},
		{name: "replace setting saves a new file", decision: TransferAccept, accepted: true, data: fileData, trusted: true, duplicateAction: file.WriteCommitReplace},
		{name: "abort setting preserves a duplicate without prompting", decision: TransferAccept, accepted: true, data: fileData, trusted: true, duplicateAction: file.WriteCommitAbort, existingFile: true},
		{name: "abort setting saves a new file", decision: TransferAccept, accepted: true, data: fileData, trusted: true, duplicateAction: file.WriteCommitAbort},
		{name: "auto-accepted truncated file fails", decision: TransferAccept, accepted: true, data: "hello", trusted: true},
		{name: "same-size corrupted file fails", decision: TransferAcceptAndTrust, accepted: true, data: "hello WORLD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			identity, err := security.GenerateIdentity()
			require.NoError(t, err)
			peer, err := security.NewPeerIdentity("sender", identity.TLSCertificate().Leaf)
			require.NoError(t, err)

			request := newValidReceiveRequest()
			request.FileSize = uint64(len(fileData))
			request.Sha256 = testChecksum([]byte(fileData))
			incoming := newReceiveTestInput(t, request, []byte(tc.data))
			var outgoing bytes.Buffer
			stream, streamClosed, _ := newReceiveTestStream(incoming.Read, outgoing.Write)
			appEvents := make(chan event.Event, 4)
			nodeEvents := make(chan event.Event, 2)
			var progressEvents []event.Event
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			settings := testManagerSettings(t)
			manager := NewManager(
				testAddr(),
				testSenderName,
				newMockReader,
				func(e event.Event) error {
					if e.Name() == ProgressReportEvtName {
						progressEvents = append(progressEvents, e)
					} else {
						appEvents <- e
					}
					return nil
				},
				func(e event.Event) error {
					select {
					case <-streamClosed:
					default:
						t.Error("completion emitted before the receive stream closed")
					}
					nodeEvents <- e
					return nil
				},
				func(got *security.PeerIdentity) (bool, error) {
					assert.Same(t, peer, got)
					return tc.trusted, nil
				},
				settings,
				ctx,
				cancel,
				nil,
			)

			downloadDir := t.TempDir()
			if tc.missingDefaultDir {
				downloadDir = filepath.Join(downloadDir, "missing")
			}
			if tc.invalidDefaultDir {
				downloadDir = filepath.Join(downloadDir, "file")
				require.NoError(t, os.WriteFile(downloadDir, nil, 0600))
			}
			require.NoError(t, settings.Update(func(data *documents.SettingsDocument) error {
				data.AutoAcceptTrustedPeers = !tc.disableAutoAccept
				data.DownloadToDefaultLocation = tc.autoDownload
				data.DefaultDownloadLocation = downloadDir
				if tc.duplicateAction != "" {
					data.DuplicateFileAction = tc.duplicateAction
				}
				return nil
			}))

			id, err := manager.Receive(stream, peer)
			require.NoError(t, err)
			var started transfer
			if !tc.autoDownload {
				var ok bool
				started, ok = manager.getTransfer(id)
				require.True(t, ok)
			}

			if !tc.trusted || tc.disableAutoAccept {
				approval := waitForReceiveEvent(t, appEvents)
				require.Equal(t, RequestTransferAcceptanceEvtName, approval.Name())
				payload, ok := approval.Payload().(*RequestTransferAcceptancePayload)
				require.True(t, ok)
				assert.Equal(t, id, payload.TransferId)
				require.NotNil(t, payload.Done)
				assert.Empty(t, nodeEvents)
				require.NoError(t, manager.SubmitTransferAcceptDecision(id, tc.decision))
			}

			destination := filepath.Join(downloadDir, "received.txt")
			if tc.autoDownload {
				destination = filepath.Join(downloadDir, request.GetFilename())
			}
			if tc.duplicate != "" || tc.existingFile {
				require.NoError(t, os.WriteFile(destination, []byte("existing"), 0600))
			}
			if tc.accepted && !tc.autoDownload {
				destinationEvent := waitForReceiveEvent(t, appEvents)
				require.Equal(t, RequestDownloadDestinationEvtName, destinationEvent.Name())
				payload, ok := destinationEvent.Payload().(*RequestDownloadDestinationPayload)
				require.True(t, ok)
				assert.Equal(t, id, payload.TransferId)
				require.NotNil(t, payload.Done)
				assert.Empty(t, nodeEvents)
				require.NoError(t, manager.SubmitDownloadDestination(id, destination))
			}
			if tc.duplicate != "" {
				duplicateEvent := waitForReceiveEvent(t, appEvents)
				require.Equal(t, ReceiveDuplicateFileNameEvtName, duplicateEvent.Name())
				assertProgressReports(t, progressEvents, id, TransferReceive, request.FileSize, uint64(len(tc.data)))
				assert.Equal(t, &ReceiveDuplicateFileNamePayload{
					TransferId: id, DestinationPath: destination, Done: started.(*receive).ctx.Done(),
				}, duplicateEvent.Payload())
				data, err := os.ReadFile(destination)
				require.NoError(t, err)
				require.Equal(t, "existing", string(data))
				require.NoError(t, manager.SubmitDuplicatedDestinationHandling(id, tc.duplicate))
			}

			if started != nil {
				waitForManagerChannel(t, started.(*receive).ctx.Done(), "receive worker")
			}
			completed := waitForReceiveEvent(t, nodeEvents)
			_, registered := manager.getTransfer(id)
			require.False(t, registered)
			assert.Equal(t, ReceiveTransferCompletedEvtName, completed.Name())
			payload, ok := completed.Payload().(*ReceiveTransferCompletedPayload)
			require.True(t, ok)
			assert.Equal(t, id, payload.TransferId)
			assert.Same(t, peer, payload.Peer)
			result, ok := payload.Result.(*ReceiveResult)
			require.True(t, ok)
			assert.Equal(t, tc.decision, result.AcceptDecision)
			assert.Equal(t, request.GetId(), result.Request.GetId())
			require.NotNil(t, result.Response)
			assert.Equal(t, tc.accepted, result.Response.GetAccepted())
			if tc.accepted {
				assert.Equal(t, destination, result.DestinationPath)
			} else {
				assert.Empty(t, result.DestinationPath)
			}
			abortedDuplicate := tc.duplicate == file.WriteCommitAbort ||
				(tc.duplicateAction == file.WriteCommitAbort && tc.existingFile)
			if abortedDuplicate {
				data, err := os.ReadFile(destination)
				require.NoError(t, err)
				assert.Equal(t, "existing", string(data))
			} else if tc.accepted && tc.data == fileData && !tc.invalidDefaultDir {
				data, err := os.ReadFile(destination)
				require.NoError(t, err)
				assert.Equal(t, fileData, string(data))
			} else {
				assert.NoFileExists(t, destination)
			}
			if abortedDuplicate {
				assert.ErrorIs(t, result.Err, context.Canceled)
			} else if tc.invalidDefaultDir {
				assert.Error(t, result.Err)
			} else if tc.accepted && tc.data != fileData {
				if len(tc.data) == len(fileData) {
					assert.ErrorContains(t, result.Err, "file SHA-256 checksum mismatch")
				} else {
					assert.ErrorContains(t, result.Err, "file size mismatch")
				}
			} else {
				assert.NoError(t, result.Err)
			}
			var response models.TransferResponse
			require.NoError(t, wire.ReadMessage(&outgoing, &response))
			var receipt models.TransferReceipt
			if tc.accepted && result.Err == nil {
				require.NoError(t, wire.ReadMessage(&outgoing, &receipt))
				assert.True(t, receipt.GetCommitted())
				assert.Equal(t, metadata.TransferProtocolVersion, receipt.GetProtocolVersion())
			} else {
				assert.Empty(t, outgoing.Bytes())
			}
			assert.Empty(t, nodeEvents)
			assert.Empty(t, appEvents)
			if tc.accepted && !tc.invalidDefaultDir {
				assertProgressReports(t, progressEvents, id, TransferReceive, request.FileSize, uint64(len(tc.data)))
			} else {
				assert.Empty(t, progressEvents)
			}
		})
	}
}

func TestNewManager(t *testing.T) {
	mockAddr := testAddr()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mgr := NewManager(
		mockAddr,
		testSenderName,
		newMockReader,
		func(e event.Event) error {
			return nil
		},
		func(event.Event) error { return nil },
		nil,
		testManagerSettings(t),
		ctx,
		cancel,
		nil,
	)

	require.NotNil(t, mgr)
	assert.NotNil(t, mgr.transfers)
	assert.Empty(t, mgr.transfers)
	assert.Equal(t, mockAddr, mgr.addr)
	assert.Equal(t, testSenderName, mgr.senderName)
	assert.Same(t, ctx, mgr.ctx)
	assert.NotNil(t, mgr.cancel)
	assert.NotNil(t, mgr.openReader)
	assert.NotNil(t, mgr.emitAppEvent)
	assert.NotNil(t, mgr.emitNodeEvent)
	assert.NotNil(t, mgr.generateID)
}

func TestManagerCleanUp(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	manager := NewManager(
		testAddr(),
		testSenderName,
		newMockReader,
		func(event.Event) error { return nil },
		func(event.Event) error { return nil },
		nil,
		testManagerSettings(t),
		ctx,
		cancel,
		nil,
	)

	manager.CleanUp()

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("manager cleanup did not cancel its context")
	}

	assert.ErrorIs(t, ctx.Err(), context.Canceled)
}

func TestGetTransfer(t *testing.T) {
	t.Parallel()

	t.Run("transfer exists", func(t *testing.T) {
		id := "test"
		transfers := make(map[string]transfer)

		transfers[id] = &send{id: id}

		manager := &Manager{transfers: transfers}
		got, ok := manager.getTransfer(id)

		require.True(t, ok)
		require.Equal(t, id, got.getId())
	})

	t.Run("transfer does not exist", func(t *testing.T) {
		id := "test"
		transfers := make(map[string]transfer)

		transfers[id] = &send{id: id}

		manager := &Manager{transfers: transfers}
		got, ok := manager.getTransfer("doesn't exist")

		require.False(t, ok)
		require.Nil(t, got)
	})
}

func TestSubmitTransferAcceptDecision(t *testing.T) {
	t.Parallel()

	const id = TransferId("transfer-123")

	t.Run("submits acceptance decision", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			acceptTransferDecision: make(chan TransferAcceptDecision, 1),
		}

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): receiveTransfer,
			},
		}

		err := manager.SubmitTransferAcceptDecision(id, TransferAccept)

		require.NoError(t, err)

		decision, ok := <-receiveTransfer.acceptTransferDecision

		require.True(t, ok)
		assert.Equal(t, TransferAccept, decision)

		_, ok = <-receiveTransfer.acceptTransferDecision
		assert.False(t, ok, "acceptance channel should be closed")
	})

	t.Run("submits rejection decision", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			acceptTransferDecision: make(chan TransferAcceptDecision, 1),
		}

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): receiveTransfer,
			},
		}

		err := manager.SubmitTransferAcceptDecision(id, TransferDecline)

		require.NoError(t, err)

		decision, ok := <-receiveTransfer.acceptTransferDecision

		require.True(t, ok)
		assert.Equal(t, TransferDecline, decision)
	})

	t.Run("transfer does not exist", func(t *testing.T) {
		t.Parallel()

		manager := &Manager{
			transfers: make(map[string]transfer),
		}

		err := manager.SubmitTransferAcceptDecision(id, TransferAccept)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "receive transfer does not exist")
	})

	t.Run("transfer is not a receive transfer", func(t *testing.T) {
		t.Parallel()

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): &send{},
			},
		}

		err := manager.SubmitTransferAcceptDecision(id, TransferAccept)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "transfer is not a receive transfer")
	})

	t.Run("only first decision is submitted", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			acceptTransferDecision: make(chan TransferAcceptDecision, 1),
		}

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): receiveTransfer,
			},
		}

		require.NoError(t, manager.SubmitTransferAcceptDecision(id, TransferDecline))
		require.NoError(t, manager.SubmitTransferAcceptDecision(id, TransferAccept))

		decision, ok := <-receiveTransfer.acceptTransferDecision

		require.True(t, ok)
		assert.Equal(t, TransferDecline, decision)
	})

	t.Run("invalid decisions leave the receiver waiting for a valid decision", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			acceptTransferDecision: make(chan TransferAcceptDecision, 1),
		}
		manager := &Manager{transfers: map[string]transfer{id: receiveTransfer}}

		for _, invalid := range []TransferAcceptDecision{-1, TransferAcceptAndTrust + 1} {
			require.ErrorContains(t, manager.SubmitTransferAcceptDecision(id, invalid), "invalid transfer acceptance decision")
		}
		require.Empty(t, receiveTransfer.acceptTransferDecision)

		require.NoError(t, manager.SubmitTransferAcceptDecision(id, TransferAcceptAndTrust))
		decision, ok := <-receiveTransfer.acceptTransferDecision
		require.True(t, ok)
		assert.Equal(t, TransferAcceptAndTrust, decision)
		_, ok = <-receiveTransfer.acceptTransferDecision
		assert.False(t, ok, "acceptance channel should be closed")
	})
}

func TestSubmitDownloadDestination(t *testing.T) {
	t.Parallel()

	const id = TransferId("transfer-123")

	t.Run("submits absolute destination", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			selectedDestination: make(chan string, 1),
		}

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): receiveTransfer,
			},
		}

		path := filepath.Join(t.TempDir(), "hello.txt")

		err := manager.SubmitDownloadDestination(id, path)

		require.NoError(t, err)

		got := <-receiveTransfer.selectedDestination

		assert.Equal(t, filepath.Clean(path), got)
		assert.True(t, filepath.IsAbs(got))
	})

	t.Run("rejects empty destination", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			selectedDestination: make(chan string, 1),
		}

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): receiveTransfer,
			},
		}

		err := manager.SubmitDownloadDestination(id, "")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "destination path is empty")
		assert.Empty(t, receiveTransfer.selectedDestination)
	})

	t.Run("rejects relative destination", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			selectedDestination: make(chan string, 1),
		}

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): receiveTransfer,
			},
		}

		err := manager.SubmitDownloadDestination(id, "tmp/hello.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "must be absolute")
		assert.Empty(t, receiveTransfer.selectedDestination)
	})

	t.Run("transfer does not exist", func(t *testing.T) {
		t.Parallel()

		manager := &Manager{
			transfers: make(map[string]transfer),
		}

		err := manager.SubmitDownloadDestination(id, filepath.Join(t.TempDir(), "hello.txt"))

		require.Error(t, err)
		assert.Contains(t, err.Error(), "receive transfer does not exist")
	})

	t.Run("transfer is not a receive transfer", func(t *testing.T) {
		t.Parallel()

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): &send{},
			},
		}

		err := manager.SubmitDownloadDestination(
			id,
			filepath.Join(t.TempDir(), "hello.txt"),
		)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "transfer is not a receive transfer")
	})

	t.Run("only first destination is submitted", func(t *testing.T) {
		t.Parallel()

		receiveTransfer := &receive{
			selectedDestination: make(chan string, 1),
		}

		manager := &Manager{
			transfers: map[string]transfer{
				string(id): receiveTransfer,
			},
		}

		firstPath := filepath.Join(t.TempDir(), "first.txt")
		secondPath := filepath.Join(t.TempDir(), "second.txt")

		require.NoError(t, manager.SubmitDownloadDestination(id, firstPath))
		require.NoError(t, manager.SubmitDownloadDestination(id, secondPath))

		got := <-receiveTransfer.selectedDestination

		assert.Equal(t, firstPath, got)

		_, ok := <-receiveTransfer.selectedDestination
		assert.False(t, ok)
	})
}
