package transfer

import (
	"airlink/internal/event"
	"airlink/internal/file"
	"airlink/internal/metadata"
	"airlink/internal/transfer/models"
	"airlink/internal/wire"
	"fmt"

	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const receiveStateTestTimeout = 2 * time.Second

var errReceiveTestStreamAborted = errors.New("receive test stream aborted")

func newReceiveTestStream(
	readFunc func([]byte) (int, error),
	writeFunc func([]byte) (int, error),
) (*mockStream, <-chan struct{}, func() int) {
	stream, closed, getCloseCount, _, _ := newReceiveTestStreamWithAbort(readFunc, writeFunc)
	return stream, closed, getCloseCount
}

func newReceiveTestStreamWithAbort(
	readFunc func([]byte) (int, error),
	writeFunc func([]byte) (int, error),
) (*mockStream, <-chan struct{}, func() int, <-chan struct{}, func() int) {
	if readFunc == nil {
		readFunc = func([]byte) (int, error) {
			return 0, io.EOF
		}
	}

	if writeFunc == nil {
		writeFunc = func(data []byte) (int, error) {
			return len(data), nil
		}
	}

	closed := make(chan struct{})
	aborted := make(chan struct{})

	var (
		closeOnce  sync.Once
		abortOnce  sync.Once
		mu         sync.Mutex
		closeCount int
		abortCount int
	)

	stream := &mockStream{
		readFunc:  readFunc,
		writeFunc: writeFunc,
		closeFunc: func() error {
			mu.Lock()
			closeCount++
			mu.Unlock()

			closeOnce.Do(func() {
				close(closed)
			})

			return nil
		},
		abortFunc: func() {
			mu.Lock()
			abortCount++
			mu.Unlock()

			abortOnce.Do(func() {
				close(aborted)
			})
		},
	}

	getCloseCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return closeCount
	}

	getAbortCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return abortCount
	}

	return stream, closed, getCloseCount, aborted, getAbortCount
}

type receiveBlockingReader struct {
	input       *bytes.Reader
	readStarted chan struct{}
	releaseRead chan struct{}
	abortRead   <-chan struct{}
	startedOnce sync.Once
}

func (r *receiveBlockingReader) Read(p []byte) (int, error) {
	if r.input.Len() > 0 {
		return r.input.Read(p)
	}

	r.startedOnce.Do(func() {
		close(r.readStarted)
	})

	select {
	case <-r.releaseRead:
		return 0, io.EOF
	case <-r.abortRead:
		return 0, errReceiveTestStreamAborted
	}
}

func newReceiveTestInput(
	t *testing.T,
	request *models.TransferRequest,
	fileData []byte,
) *bytes.Reader {
	t.Helper()

	var incoming bytes.Buffer

	require.NoError(t, wire.WriteMessage(&incoming, request))

	_, err := incoming.Write(fileData)
	require.NoError(t, err)

	return bytes.NewReader(incoming.Bytes())
}

func newReceiveTestTransfer(
	stream TransferStream,
	handlers ...event.EmitEventFunc,
) *receive {
	if stream == nil {
		stream = &mockStream{}
	}

	emitEvent := event.EmitEventFunc(func(event.Event) error {
		return nil
	})

	if len(handlers) > 0 {
		emitEvent = handlers[0]
	}

	return newReceiveTransfer(
		stream,
		newMockWriter,
		emitEvent,
		nil,
		context.Background(),
		func() {},
		receiveStateTestTimeout,
		true,
		false,
		"",
		file.WriteCommitRaise,
	)
}

func newReceiveTestTransferWithContext(
	stream TransferStream,
	emitEvent event.EmitEventFunc,
	ctx context.Context,
	cancel context.CancelFunc,
	timeout time.Duration,
) *receive {
	return newReceiveTransfer(stream, file.OpenWriter, emitEvent, nil, ctx, cancel, timeout, true, false, "", file.WriteCommitRaise)
}

func testChecksum(data []byte) []byte {
	sum := sha256.Sum256(data)
	return sum[:]
}

func newValidReceiveRequest() *models.TransferRequest {
	return &models.TransferRequest{
		ProtocolVersion: metadata.TransferProtocolVersion,
		Id:              "request-123",
		Filename:        "hello.txt",
		Extension:       ".txt",
		FileSize:        5,
		Sha256:          testChecksum([]byte("hello")),
		Mime:            "text/plain",
		SenderIp:        "192.0.2.10",
	}
}

func waitForReceiveChannel(
	t *testing.T,
	ch <-chan struct{},
	resource string,
) {
	t.Helper()

	select {
	case <-ch:
	case <-time.After(receiveStateTestTimeout):
		t.Fatalf("timed out waiting for %s", resource)
	}
}

func waitForReceiveResult(
	t *testing.T,
	done <-chan TransferResult,
) TransferResult {
	t.Helper()

	select {
	case result := <-done:
		return result
	case <-time.After(receiveStateTestTimeout):
		t.Fatal("timed out waiting for receive transfer")
		return nil
	}
}

func waitForReceiveEvent(
	t *testing.T,
	events <-chan event.Event,
) event.Event {
	t.Helper()

	select {
	case got := <-events:
		return got
	case <-time.After(receiveStateTestTimeout):
		t.Fatal("timed out waiting for transfer event")
		return nil
	}
}

func assertReceiveStreamClosedOnce(
	t *testing.T,
	closeCount func() int,
) {
	t.Helper()

	assert.Equal(t, 1, closeCount(), "stream should be closed exactly once")
}

type receiveAbortErrorWriter struct {
	*mockWriter
	abortErr error
}

func (w *receiveAbortErrorWriter) Abort() error {
	w.calls = append(w.calls, "abort")
	return w.abortErr
}

func TestNewReceiveTransfer(t *testing.T) {
	t.Parallel()

	stream, _, _ := newReceiveTestStream(nil, nil)
	transfer := newReceiveTestTransfer(stream)

	require.NotNil(t, transfer)
	assert.Empty(t, transfer.id)
	assert.Equal(t, receiveInit, transfer.state)
	assert.NotNil(t, transfer.request)
	assert.Same(t, stream, transfer.stream)
	assert.NotNil(t, transfer.acceptTransferDecision)
	assert.Equal(t, 1, cap(transfer.acceptTransferDecision))
	assert.NotNil(t, transfer.selectedDestination)
	assert.Equal(t, 1, cap(transfer.selectedDestination))
	assert.False(t, transfer.consumed)
	assert.NotNil(t, transfer.emitAppEvent)
	assert.NotNil(t, transfer.ctx)
	assert.NotNil(t, transfer.cancel)
	assert.Equal(t, receiveStateTestTimeout, transfer.approvalWaitTimeoutDur)
}

func TestReceiveSetID(t *testing.T) {
	t.Parallel()

	t.Run("sets ID", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)
		id := metadata.TransferId("transfer-123")

		transfer.setId(id)

		assert.Equal(t, id, transfer.getId())
	})

	t.Run("only sets ID once", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)

		transfer.setId("first-id")
		transfer.setId("second-id")

		assert.Equal(t, metadata.TransferId("first-id"), transfer.getId())
	})
}

func TestReceiveIngestRequest(t *testing.T) {
	t.Parallel()

	t.Run("rejects missing or invalid checksum", func(t *testing.T) {
		t.Parallel()
		for _, checksum := range [][]byte{nil, {1, 2, 3}} {
			request := newValidReceiveRequest()
			request.Sha256 = checksum
			incoming := newReceiveTestInput(t, request, nil)
			stream, _, _ := newReceiveTestStream(incoming.Read, nil)
			transfer := newReceiveTestTransfer(stream)
			transfer.state = receiveIngestingRequest
			require.ErrorContains(t, transfer.ingestRequst(), "invalid transfer SHA-256 checksum length")
		}
	})

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		expectedRequest := newValidReceiveRequest()

		incoming := newReceiveTestInput(t, expectedRequest, nil)

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveIngestingRequest

		err := transfer.ingestRequst()

		require.NoError(t, err)
		assert.True(t, proto.Equal(expectedRequest, transfer.request))
	})

	t.Run("invalid state", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveInit

		err := transfer.ingestRequst()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "receive state is not")
	})

	t.Run("nil request", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveIngestingRequest
		transfer.request = nil

		err := transfer.ingestRequst()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "receive request nil")
	})

	t.Run("stream read error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("stream read failed")

		stream, _, _ := newReceiveTestStream(
			func([]byte) (int, error) {
				return 0, expectedErr
			},
			nil,
		)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveIngestingRequest

		err := transfer.ingestRequst()

		require.ErrorIs(t, err, expectedErr)
	})

	t.Run("malformed protobuf", func(t *testing.T) {
		t.Parallel()

		incoming := bytes.NewReader([]byte{
			0, 0, 0, 1, 0xff,
		})

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveIngestingRequest

		err := transfer.ingestRequst()

		require.Error(t, err)
	})
}

func TestReceiveRequestUserTransferAcceptance(t *testing.T) {
	t.Parallel()

	t.Run("emits acceptance event", func(t *testing.T) {
		t.Parallel()

		var emitted event.Event

		transfer := newReceiveTestTransfer(nil)
		transfer.request = newValidReceiveRequest()
		transfer.request.SenderName = "Test sender"
		transfer.emitAppEvent = func(got event.Event) error {
			emitted = got
			return nil
		}

		id := metadata.TransferId("transfer-123")

		err := transfer.requestUserTransferAcceptance(id, nil)

		require.NoError(t, err)
		require.NotNil(t, emitted)

		assert.Equal(t, RequestTransferAcceptanceEvtName, emitted.Name())

		payload, ok := emitted.Payload().(*RequestTransferAcceptancePayload)
		require.True(t, ok)

		assert.Equal(t, id, payload.TransferId)
		assert.Equal(t, transfer.request.GetFilename(), payload.Filename)
		assert.Equal(t, transfer.request.GetFileSize(), payload.FileSize)
		assert.Equal(t, transfer.request.GetMime(), payload.Mime)
		assert.Equal(t, transfer.request.GetSenderName(), payload.SenderName)
	})

	t.Run("propagates event publishing error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("event publishing failed")

		transfer := newReceiveTestTransfer(nil)
		transfer.emitAppEvent = func(event.Event) error {
			return expectedErr
		}

		err := transfer.requestUserTransferAcceptance("transfer-123", nil)

		require.ErrorIs(t, err, expectedErr)
	})
}

func TestReceiveUserTransferAcceptanceDecision(t *testing.T) {
	t.Parallel()

	t.Run("decision can be submitted before receiver waits", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)

		submitted := make(chan struct{})

		go func() {
			transfer.userTransferAcceptanceDecision(TransferAcceptAndTrust)
			close(submitted)
		}()

		select {
		case <-submitted:
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("decision submission blocked")
		}

		decision, ok := <-transfer.acceptTransferDecision

		require.True(t, ok)
		assert.Equal(t, TransferAcceptAndTrust, decision)
	})

	t.Run("only first decision is accepted", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)

		transfer.userTransferAcceptanceDecision(TransferDecline)
		transfer.userTransferAcceptanceDecision(TransferAccept)

		decision, ok := <-transfer.acceptTransferDecision

		require.True(t, ok)
		assert.Equal(t, TransferDecline, decision)

		_, ok = <-transfer.acceptTransferDecision
		assert.False(t, ok, "acceptance channel should be closed")
	})
}

func TestReceiveRequestDownloadDestination(t *testing.T) {
	t.Parallel()

	t.Run("emits destination request event", func(t *testing.T) {
		t.Parallel()

		var emitted event.Event

		transfer := newReceiveTestTransfer(nil)
		transfer.emitAppEvent = func(got event.Event) error {
			emitted = got
			return nil
		}

		id := metadata.TransferId("transfer-123")

		err := transfer.requestDownloadDestination(id, nil)

		require.NoError(t, err)
		require.NotNil(t, emitted)

		assert.Equal(t, RequestDownloadDestinationEvtName, emitted.Name())

		payload, ok := emitted.Payload().(*RequestDownloadDestinationPayload)
		require.True(t, ok)

		assert.Equal(t, id, payload.TransferId)
	})

	t.Run("propagates event publishing error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("destination event publishing failed")

		transfer := newReceiveTestTransfer(nil)
		transfer.emitAppEvent = func(event.Event) error {
			return expectedErr
		}

		err := transfer.requestDownloadDestination("transfer-123", nil)

		require.ErrorIs(t, err, expectedErr)
	})
}

func TestReceiveUserDownloadDestinationDecision(t *testing.T) {
	t.Parallel()

	t.Run("rejects empty path", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)

		err := transfer.userDownloadDestinationDecision("")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "destination path is empty")
	})

	t.Run("rejects relative path", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)

		err := transfer.userDownloadDestinationDecision("tmp/hello.txt")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "must be absolute")
	})

	t.Run("accepts absolute path and cleans it", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)

		dir := t.TempDir()

		path := dir +
			string(filepath.Separator) +
			"nested" +
			string(filepath.Separator) +
			".." +
			string(filepath.Separator) +
			"hello.txt"

		err := transfer.userDownloadDestinationDecision(path)

		require.NoError(t, err)

		got := <-transfer.selectedDestination

		assert.Equal(t, filepath.Clean(path), got)
		assert.True(t, filepath.IsAbs(got))
	})

	t.Run("decision can be submitted before receiver waits", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)
		path := filepath.Join(t.TempDir(), "hello.txt")

		submitted := make(chan error, 1)

		go func() {
			submitted <- transfer.userDownloadDestinationDecision(path)
		}()

		select {
		case err := <-submitted:
			require.NoError(t, err)
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("destination submission blocked")
		}

		assert.Equal(t, filepath.Clean(path), <-transfer.selectedDestination)
	})

	t.Run("only first destination is accepted", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)

		firstPath := filepath.Join(t.TempDir(), "first.txt")
		secondPath := filepath.Join(t.TempDir(), "second.txt")

		require.NoError(t,
			transfer.userDownloadDestinationDecision(firstPath),
		)

		require.NoError(t,
			transfer.userDownloadDestinationDecision(secondPath),
		)

		got := <-transfer.selectedDestination

		assert.Equal(t, firstPath, got)

		_, ok := <-transfer.selectedDestination
		assert.False(t, ok)
	})
}

func TestReceiveProcessResponseDefaultDownload(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		path     func(*testing.T) string
		filename string
		wantErr  bool
	}{
		{name: "existing directory", path: func(t *testing.T) string { return t.TempDir() }, filename: "hello.txt"},
		{name: "existing file at destination", path: func(t *testing.T) string {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "hello.txt"), nil, 0600))
			return dir
		}, filename: "hello.txt"},
		{name: "empty directory setting", path: func(*testing.T) string { return "" }, filename: "hello.txt", wantErr: true},
		{name: "relative directory", path: func(*testing.T) string { return "downloads" }, filename: "hello.txt", wantErr: true},
		{name: "missing directory", path: func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") }, filename: "hello.txt"},
		{name: "directory setting is a file", path: func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "file")
			require.NoError(t, os.WriteFile(path, nil, 0600))
			return path
		}, filename: "hello.txt"},
		{name: "directory at destination", path: func(t *testing.T) string {
			dir := t.TempDir()
			require.NoError(t, os.Mkdir(filepath.Join(dir, "hello.txt"), 0700))
			return dir
		}, filename: "hello.txt"},
		{name: "symlink at destination", path: func(t *testing.T) string {
			dir := t.TempDir()
			if err := os.Symlink(filepath.Join(t.TempDir(), "outside.txt"), filepath.Join(dir, "hello.txt")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			return dir
		}, filename: "hello.txt"},
		{name: "path traversal", path: func(t *testing.T) string { return t.TempDir() }, filename: "../hello.txt", wantErr: true},
		{name: "absolute filename", path: func(t *testing.T) string { return t.TempDir() }, filename: "/hello.txt", wantErr: true},
		{name: "empty filename", path: func(t *testing.T) string { return t.TempDir() }, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir := tc.path(t)
			transfer := newReceiveTestTransfer(nil)
			transfer.id = "transfer-123"
			transfer.state = receiveProcessingRequest
			transfer.request = newValidReceiveRequest()
			transfer.request.Filename = tc.filename
			transfer.requireAcceptance = false
			transfer.downloadToDefaultPath = true
			transfer.defaultDownloadPath = dir

			transfer.emitAppEvent = func(got event.Event) error {
				t.Errorf("unexpected event: %s", got.Name())
				return fmt.Errorf("unexpected event: %s", got.Name())
			}

			response, destination, err := transfer.processResponse()
			if tc.wantErr {
				require.Error(t, err)
				assert.Nil(t, response)
				assert.Empty(t, destination)
				return
			}
			require.NoError(t, err)
			require.True(t, response.GetAccepted())
			assert.Equal(t, filepath.Join(dir, tc.filename), destination)
		})
	}
}

func TestReceiveProcessResponse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		decision TransferAcceptDecision
		accepted bool
	}{
		{
			name:     "accepted",
			decision: TransferAccept,
			accepted: true,
		},
		{
			name:     "rejected",
			decision: TransferDecline,
			accepted: false,
		},
		{name: "accepted and trusted", decision: TransferAcceptAndTrust, accepted: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			events := make(chan event.Event, 2)

			transfer := newReceiveTestTransfer(nil)
			transfer.id = "transfer-123"
			transfer.state = receiveProcessingRequest
			transfer.request = newValidReceiveRequest()
			transfer.emitAppEvent = func(got event.Event) error {
				events <- got
				return nil
			}

			type responseResult struct {
				response        *models.TransferResponse
				destinationPath string
				err             error
			}

			resultCh := make(chan responseResult, 1)

			go func() {
				response, path, err := transfer.processResponse()

				resultCh <- responseResult{
					response:        response,
					destinationPath: path,
					err:             err,
				}
			}()

			// First event: request acceptance.
			gotEvent := waitForReceiveEvent(t, events)

			assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())

			payload, ok := gotEvent.Payload().(*RequestTransferAcceptancePayload)
			require.True(t, ok)
			assert.Equal(t, transfer.id, payload.TransferId)

			// Submit the user's acceptance decision.
			transfer.userTransferAcceptanceDecision(tt.decision)

			var expectedPath string

			if tt.accepted {
				// Second event: request download destination.
				gotEvent = waitForReceiveEvent(t, events)

				assert.Equal(t, RequestDownloadDestinationEvtName, gotEvent.Name())

				destinationPayload, ok := gotEvent.Payload().(*RequestDownloadDestinationPayload)
				require.True(t, ok)
				assert.Equal(t, transfer.id, destinationPayload.TransferId)

				expectedPath = filepath.Join(t.TempDir(), "hello.txt")

				require.NoError(t,
					transfer.userDownloadDestinationDecision(expectedPath),
				)
			}

			var result responseResult

			select {
			case result = <-resultCh:
			case <-time.After(receiveStateTestTimeout):
				t.Fatal("timed out waiting for response processing")
			}

			require.NoError(t, result.err)
			require.NotNil(t, result.response)

			assert.Equal(t, tt.accepted, result.response.GetAccepted())
			assert.Equal(t, transfer.request.GetId(), result.response.GetId())
			assert.Equal(t, expectedPath, result.destinationPath)

			if !tt.accepted {
				assert.Empty(t, transfer.selectedDestination)
			}
		})
	}

	t.Run("times out while waiting for acceptance", func(t *testing.T) {
		t.Parallel()

		events := make(chan event.Event, 1)
		stream, _, _, aborted, getAbortCount := newReceiveTestStreamWithAbort(nil, nil)
		transfer := newReceiveTestTransferWithContext(
			stream,
			func(got event.Event) error {
				events <- got
				return nil
			},
			context.Background(),
			func() {},
			30*time.Millisecond,
		)
		transfer.id = "transfer-123"
		transfer.state = receiveProcessingRequest
		transfer.request = newValidReceiveRequest()

		type responseResult struct {
			response        *models.TransferResponse
			destinationPath string
			err             error
		}

		resultCh := make(chan responseResult, 1)
		go func() {
			response, path, err := transfer.processResponse()
			resultCh <- responseResult{
				response:        response,
				destinationPath: path,
				err:             err,
			}
		}()

		gotEvent := waitForReceiveEvent(t, events)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())

		var result responseResult
		select {
		case result = <-resultCh:
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("timed out waiting for approval deadline")
		}

		require.ErrorIs(t, result.err, context.DeadlineExceeded)
		assert.Nil(t, result.response)
		assert.Empty(t, result.destinationPath)
		waitForReceiveChannel(t, aborted, "stream abort")
		assert.Equal(t, 1, getAbortCount())
	})

	t.Run("times out while waiting for destination", func(t *testing.T) {
		t.Parallel()

		events := make(chan event.Event, 2)
		stream, _, _, aborted, getAbortCount := newReceiveTestStreamWithAbort(nil, nil)
		transfer := newReceiveTestTransferWithContext(
			stream,
			func(got event.Event) error {
				events <- got
				return nil
			},
			context.Background(),
			func() {},
			30*time.Millisecond,
		)
		transfer.id = "transfer-123"
		transfer.state = receiveProcessingRequest
		transfer.request = newValidReceiveRequest()

		resultCh := make(chan error, 1)
		go func() {
			_, _, err := transfer.processResponse()
			resultCh <- err
		}()

		gotEvent := waitForReceiveEvent(t, events)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())
		transfer.userTransferAcceptanceDecision(TransferAccept)

		gotEvent = waitForReceiveEvent(t, events)
		assert.Equal(t, RequestDownloadDestinationEvtName, gotEvent.Name())

		var err error
		select {
		case err = <-resultCh:
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("timed out waiting for approval deadline")
		}

		require.ErrorIs(t, err, context.DeadlineExceeded)
		waitForReceiveChannel(t, aborted, "stream abort")
		assert.Equal(t, 1, getAbortCount())
	})

	t.Run("cancellation aborts while decision event delivery is blocked", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		stream, _, _, aborted, _ := newReceiveTestStreamWithAbort(nil, nil)
		delivering := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		unblock := func() { releaseOnce.Do(func() { close(release) }) }
		defer unblock()

		transfer := newReceiveTestTransferWithContext(
			stream,
			func(event.Event) error {
				close(delivering)
				<-release
				return nil
			},
			ctx,
			cancel,
			receiveStateTestTimeout,
		)
		transfer.setId("transfer-123")
		transfer.state = receiveProcessingRequest

		result := make(chan error, 1)
		go func() {
			_, _, err := transfer.processResponse()
			result <- err
		}()

		waitForReceiveChannel(t, delivering, "decision event delivery")
		cancel()
		waitForReceiveChannel(t, aborted, "stream abort")
		unblock()

		select {
		case err := <-result:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("receive did not finish after event delivery resumed")
		}
	})

	t.Run("parent cancellation interrupts approval wait", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		events := make(chan event.Event, 1)
		stream, _, _, aborted, getAbortCount := newReceiveTestStreamWithAbort(nil, nil)
		transfer := newReceiveTestTransferWithContext(
			stream,
			func(got event.Event) error {
				events <- got
				return nil
			},
			ctx,
			cancel,
			time.Second,
		)
		transfer.id = "transfer-123"
		transfer.state = receiveProcessingRequest
		transfer.request = newValidReceiveRequest()

		resultCh := make(chan error, 1)
		go func() {
			_, _, err := transfer.processResponse()
			resultCh <- err
		}()

		gotEvent := waitForReceiveEvent(t, events)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())
		cancel()

		select {
		case err := <-resultCh:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("timed out waiting for parent cancellation")
		}

		waitForReceiveChannel(t, aborted, "stream abort")
		assert.Equal(t, 1, getAbortCount())
		assert.Empty(t, events)
	})

	t.Run("parent cancellation interrupts destination wait", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		events := make(chan event.Event, 2)
		stream, _, _, aborted, getAbortCount := newReceiveTestStreamWithAbort(nil, nil)
		transfer := newReceiveTestTransferWithContext(
			stream,
			func(got event.Event) error {
				events <- got
				return nil
			},
			ctx,
			cancel,
			time.Second,
		)
		transfer.id = "transfer-123"
		transfer.state = receiveProcessingRequest
		transfer.request = newValidReceiveRequest()

		resultCh := make(chan error, 1)
		go func() {
			_, _, err := transfer.processResponse()
			resultCh <- err
		}()

		gotEvent := waitForReceiveEvent(t, events)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())
		transfer.userTransferAcceptanceDecision(TransferAccept)

		gotEvent = waitForReceiveEvent(t, events)
		assert.Equal(t, RequestDownloadDestinationEvtName, gotEvent.Name())
		cancel()

		select {
		case err := <-resultCh:
			require.ErrorIs(t, err, context.Canceled)
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("timed out waiting for parent cancellation")
		}

		waitForReceiveChannel(t, aborted, "stream abort")
		assert.Equal(t, 1, getAbortCount())
		assert.Empty(t, events)
	})

	t.Run("invalid state", func(t *testing.T) {
		t.Parallel()

		transfer := newReceiveTestTransfer(nil)
		transfer.state = receiveInit

		response, path, err := transfer.processResponse()

		require.Error(t, err)
		assert.Nil(t, response)
		assert.Empty(t, path)
	})

	t.Run("acceptance event publishing error", func(t *testing.T) {

		t.Parallel()

		expectedErr := errors.New("event publishing failed")

		transfer := newReceiveTestTransfer(nil)
		transfer.id = "transfer-123"
		transfer.state = receiveProcessingRequest
		transfer.request = newValidReceiveRequest()
		transfer.emitAppEvent = func(event.Event) error {
			return expectedErr
		}

		response, path, err := transfer.processResponse()

		require.ErrorIs(t, err, expectedErr)
		assert.Nil(t, response)
		assert.Empty(t, path)
	})

	t.Run("destination event publishing error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("destination event publishing failed")

		events := make(chan event.Event, 1)
		callCount := 0

		transfer := newReceiveTestTransfer(nil)
		transfer.id = "transfer-123"
		transfer.state = receiveProcessingRequest
		transfer.request = newValidReceiveRequest()
		transfer.emitAppEvent = func(e event.Event) error {
			callCount++

			if callCount == 2 {
				return expectedErr
			}

			events <- e
			return nil
		}

		resultCh := make(chan error, 1)

		go func() {
			_, _, err := transfer.processResponse()
			resultCh <- err
		}()

		gotEvent := waitForReceiveEvent(t, events)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())

		transfer.userTransferAcceptanceDecision(TransferAccept)

		select {
		case err := <-resultCh:
			require.ErrorIs(t, err, expectedErr)
		case <-time.After(receiveStateTestTimeout):
			t.Fatal("timed out waiting for destination event error")
		}
	})
}

func TestReceiveSendResponse(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()

		var outgoing bytes.Buffer

		stream, _, _ := newReceiveTestStream(nil, outgoing.Write)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveRespond
		transfer.response = &models.TransferResponse{
			Id:       "request-123",
			Accepted: true,
		}

		err := transfer.sendResponse()

		require.NoError(t, err)

		response := &models.TransferResponse{}
		require.NoError(t, wire.ReadMessage(&outgoing, response))

		assert.Equal(t, "request-123", response.GetId())
		assert.True(t, response.GetAccepted())
	})

	t.Run("invalid state", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveProcessingRequest
		transfer.response = &models.TransferResponse{
			Accepted: true,
		}

		err := transfer.sendResponse()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "receive state is not")
	})

	t.Run("write error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("stream write failed")

		stream, _, _ := newReceiveTestStream(
			nil,
			func([]byte) (int, error) {
				return 0, expectedErr
			},
		)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveRespond
		transfer.response = &models.TransferResponse{
			Accepted: true,
		}

		err := transfer.sendResponse()

		require.ErrorIs(t, err, expectedErr)
	})
}

func TestReceiveData(t *testing.T) {
	t.Parallel()

	t.Run("cancellation before commit aborts verified staging file", func(t *testing.T) {
		t.Parallel()

		data := []byte("hello")
		stream, _, _ := newReceiveTestStream(bytes.NewReader(data).Read, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		transfer := newReceiveTestTransferWithContext(stream, func(e event.Event) error {
			if e.Name() == ProgressReportEvtName && e.Payload().(*ProgressReportPayload).BytesProcessed == uint64(len(data)) {
				cancel()
			}
			return nil
		}, ctx, cancel, receiveStateTestTimeout)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{FileSize: uint64(len(data)), Sha256: testChecksum(data)}
		writer := &mockWriter{}
		transfer.openWriter = func(string) (file.Writer, error) { return writer, nil }

		n, err := transfer.receiveData()
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, len(data), n)
		assert.Equal(t, []string{"close", "abort"}, writer.calls)
		assert.Empty(t, writer.commitModes)
	})

	t.Run("receives data", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{
			FileSize: uint64(len(data)),
			Sha256:   testChecksum([]byte(data)),
		}

		n, err := transfer.receiveData()

		require.NoError(t, err)
		assert.Equal(t, len(data), n)
	})

	t.Run("writes data using writer", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{
			FileSize: uint64(len(data)),
			Sha256:   testChecksum([]byte(data)),
		}

		writer, err := newMockWriter("test/")
		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, err
		}

		require.NoError(t, err)

		n, err := transfer.receiveData()

		require.NoError(t, err)

		mw, ok := writer.(*mockWriter)
		require.True(t, ok)

		assert.Equal(t, len(mw.data), n)
		assert.Equal(t, string(mw.data), data)
	})

	t.Run("receives data around the buffer boundary", func(t *testing.T) {
		for _, testCase := range []struct {
			name string
			size int
		}{
			{name: "empty file", size: 0},
			{name: "exactly one receive buffer", size: metadata.TransferReceiveBufferBytes},
			{name: "one byte larger than receive buffer", size: metadata.TransferReceiveBufferBytes + 1},
		} {
			t.Run(testCase.name, func(t *testing.T) {
				t.Parallel()

				data := bytes.Repeat([]byte("x"), testCase.size)
				incoming := bytes.NewReader(data)
				stream, _, _ := newReceiveTestStream(incoming.Read, nil)
				var reports []event.Event
				transfer := newReceiveTestTransfer(stream, func(e event.Event) error {
					reports = append(reports, e)
					return errors.New("progress publishing failed")
				})
				transfer.setId("receive-data")
				transfer.state = receiveReceiving
				transfer.request = &models.TransferRequest{FileSize: uint64(len(data)), Sha256: testChecksum([]byte(data))}

				writer := &mockWriter{}
				transfer.openWriter = func(string) (file.Writer, error) {
					return writer, nil
				}

				n, err := transfer.receiveData()

				require.NoError(t, err)
				assert.Equal(t, testCase.size, n)
				assert.Equal(t, string(data), writer.data)
				assert.Equal(t, []string{"close", "commit"}, writer.calls)
				assert.Equal(t, []file.WriterCommitMode{file.WriteCommitRaise}, writer.commitModes)
				assertProgressReports(t, reports, "receive-data", metadata.TransferReceive, uint64(len(data)), uint64(len(data)))
			})
		}
	})

	t.Run("invalid state", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveInit

		n, err := transfer.receiveData()

		require.Error(t, err)
		assert.Zero(t, n)
		assert.Contains(t, err.Error(), "receive state is not")
	})

	t.Run("read error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("stream read failed")

		stream, _, _ := newReceiveTestStream(
			func([]byte) (int, error) {
				return 0, expectedErr
			},
			nil,
		)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{FileSize: 5}

		n, err := transfer.receiveData()

		require.ErrorIs(t, err, expectedErr)
		assert.Zero(t, n)
	})

	t.Run("counts bytes before read error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("stream read failed")
		readCalls := 0

		stream, _, _ := newReceiveTestStream(
			func(p []byte) (int, error) {
				readCalls++

				if readCalls == 1 {
					return copy(p, []byte("hello")), nil
				}

				return 0, expectedErr
			},
			nil,
		)

		var reports []event.Event
		transfer := newReceiveTestTransfer(stream, func(e event.Event) error {
			reports = append(reports, e)
			return nil
		})
		transfer.setId("interrupted-receive")
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{FileSize: 10}

		n, err := transfer.receiveData()

		require.ErrorIs(t, err, expectedErr)
		assert.Equal(t, 5, n)
		assertProgressReports(t, reports, "interrupted-receive", metadata.TransferReceive, 10, 5)
	})

	t.Run("commits writer after receiving data", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{
			FileSize: uint64(len(data)),
			Sha256:   testChecksum([]byte(data)),
		}

		writer, err := newMockWriter("test/")
		require.NoError(t, err)

		mw := writer.(*mockWriter)
		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.NoError(t, err)
		assert.Equal(t, len(data), n)
		assert.Equal(t, data, mw.data)
		assert.Equal(t, []string{"close", "commit"}, mw.calls)
		assert.Equal(t, file.WriteCommitRaise, mw.commitModes[0])
	})

	t.Run("aborts writer when stream read fails", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("stream read failed")

		stream, _, _ := newReceiveTestStream(
			func([]byte) (int, error) {
				return 0, expectedErr
			},
			nil,
		)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{FileSize: 5}

		writer, err := newMockWriter("test/")
		require.NoError(t, err)

		mw := writer.(*mockWriter)
		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.ErrorIs(t, err, expectedErr)
		assert.Zero(t, n)
		assert.Equal(t, []string{"abort"}, mw.calls)
	})

	t.Run("joins writer abort error with receive error", func(t *testing.T) {
		t.Parallel()

		readErr := errors.New("stream read failed")
		abortErr := errors.New("writer abort failed")
		stream, _, _ := newReceiveTestStream(
			func([]byte) (int, error) {
				return 0, readErr
			},
			nil,
		)
		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving

		writer := &receiveAbortErrorWriter{
			mockWriter: &mockWriter{},
			abortErr:   abortErr,
		}
		transfer.openWriter = func(string) (file.Writer, error) {
			return writer, nil
		}

		_, err := transfer.receiveData()

		require.ErrorIs(t, err, readErr)
		assert.ErrorIs(t, err, abortErr)
		assert.Equal(t, []string{"abort"}, writer.calls)
	})

	t.Run("aborts writer when write fails", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("writer write failed")
		incoming := bytes.NewReader([]byte("hello"))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{FileSize: 5}

		writer, err := newMockWriter("test/")
		require.NoError(t, err)

		mw := writer.(*mockWriter)
		mw.writeErr = expectedErr

		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.ErrorIs(t, err, expectedErr)
		assert.Zero(t, n)
		assert.Equal(t, []string{"abort"}, mw.calls)
	})

	t.Run("requests duplicate handling and retries commit", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.destinationPath = "test/hello.txt"
		transfer.setId("test-transfer-id")
		transfer.request = &models.TransferRequest{
			FileSize: uint64(len(data)),
			Sha256:   testChecksum([]byte(data)),
		}
		transfer.handleDupDestination = make(chan file.WriterCommitMode, 1)

		writer := &mockWriter{
			path:         transfer.destinationPath,
			commitErrors: []error{file.DuplicateFileFound},
		}

		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, nil
		}

		// Simulate the user choosing to replace the existing file.
		transfer.duplicatedFileHandlingDecision(file.WriteCommitReplace)

		n, err := transfer.receiveData()

		require.NoError(t, err)
		assert.Equal(t, len(data), n)
		assert.Equal(t, data, writer.data)
		assert.Equal(t, []string{"close", "commit", "commit"}, writer.calls)
		assert.Equal(t, []file.WriterCommitMode{
			file.WriteCommitRaise,
			file.WriteCommitReplace,
		}, writer.commitModes)
	})

	t.Run("aborts without retrying commit when duplicate is declined", func(t *testing.T) {
		t.Parallel()

		for _, policy := range []file.WriterCommitMode{file.WriteCommitRaise, file.WriteCommitAbort} {
			t.Run(string(policy), func(t *testing.T) {
				data := "hello"
				stream, _, _ := newReceiveTestStream(bytes.NewReader([]byte(data)).Read, nil)
				transfer := newReceiveTestTransfer(stream)
				transfer.state = receiveReceiving
				transfer.destinationPath = "test/hello.txt"
				transfer.request = &models.TransferRequest{FileSize: uint64(len(data)), Sha256: testChecksum([]byte(data))}
				transfer.dupFileAction = policy

				writer := &mockWriter{commitErrors: []error{file.DuplicateFileFound}}
				transfer.openWriter = func(string) (file.Writer, error) {
					return writer, nil
				}
				if policy == file.WriteCommitRaise {
					transfer.duplicatedFileHandlingDecision(file.WriteCommitAbort)
				}

				n, err := transfer.receiveData()
				require.ErrorIs(t, err, context.Canceled)
				assert.Equal(t, len(data), n)
				assert.Equal(t, []string{"close", "commit", "abort"}, writer.calls)
				assert.Equal(t, []file.WriterCommitMode{policy}, writer.commitModes)
			})
		}
	})

	t.Run("propagates terminal commit errors for every policy", func(t *testing.T) {
		t.Parallel()

		for _, policy := range []file.WriterCommitMode{file.WriteCommitRaise, file.WriteCommitReplace, file.WriteCommitAbort} {
			t.Run(string(policy), func(t *testing.T) {
				data := "hello"
				stream, _, _ := newReceiveTestStream(bytes.NewReader([]byte(data)).Read, nil)
				transfer := newReceiveTestTransfer(stream, func(e event.Event) error {
					require.Equal(t, ProgressReportEvtName, e.Name())
					return nil
				})
				transfer.state = receiveReceiving
				transfer.request = &models.TransferRequest{FileSize: uint64(len(data)), Sha256: testChecksum([]byte(data))}
				transfer.dupFileAction = policy

				commitErr := errors.New("commit failed")
				writer := &mockWriter{commitErrors: []error{commitErr}}
				transfer.openWriter = func(string) (file.Writer, error) { return writer, nil }

				_, err := transfer.receiveData()
				require.ErrorIs(t, err, commitErr)
				assert.Equal(t, []file.WriterCommitMode{policy}, writer.commitModes)
				assert.Equal(t, []string{"close", "commit", "abort"}, writer.calls)
			})
		}
	})

	t.Run("cancels while waiting for duplicate handling", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))
		stream, _, _ := newReceiveTestStream(incoming.Read, nil)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		transfer := newReceiveTestTransferWithContext(
			stream,
			event.EmitEventFunc(func(e event.Event) error {
				if e.Name() == ReceiveDuplicateFileNameEvtName {
					cancel()
				}
				return nil
			}),
			ctx,
			cancel,
			receiveStateTestTimeout,
		)
		transfer.state = receiveReceiving
		transfer.destinationPath = "test/hello.txt"
		transfer.request = &models.TransferRequest{FileSize: uint64(len(data)), Sha256: testChecksum([]byte(data))}

		writer := &mockWriter{commitErrors: []error{file.DuplicateFileFound}}
		transfer.openWriter = func(string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, len(data), n)
		assert.Equal(t, []string{"close", "commit", "abort"}, writer.calls)
		assert.Equal(t, []file.WriterCommitMode{file.WriteCommitRaise}, writer.commitModes)
	})

	t.Run("returns error when duplicate decision channel is closed", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))
		stream, _, _ := newReceiveTestStream(incoming.Read, nil)
		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.destinationPath = "test/hello.txt"
		transfer.request = &models.TransferRequest{FileSize: uint64(len(data)), Sha256: testChecksum([]byte(data))}
		transfer.handleDupDestination = make(chan file.WriterCommitMode)
		close(transfer.handleDupDestination)

		writer := &mockWriter{commitErrors: []error{file.DuplicateFileFound}}
		transfer.openWriter = func(string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "duplicate file handling decision channel closed")
		assert.Equal(t, len(data), n)
		assert.Equal(t, []string{"close", "commit", "abort"}, writer.calls)
		assert.Equal(t, []file.WriterCommitMode{file.WriteCommitRaise}, writer.commitModes)
	})

	t.Run("aborts writer when duplicate handling request fails", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.destinationPath = ""
		transfer.request = &models.TransferRequest{
			FileSize: uint64(len(data)),
			Sha256:   testChecksum([]byte(data)),
		}

		writer := &mockWriter{
			commitErrors: []error{file.DuplicateFileFound},
		}

		// The mock accepts an empty path so we can exercise the
		// duplicate handling error path.
		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "destination path is empty")
		assert.Equal(t, len(data), n)
		assert.Equal(t, []string{"close", "commit", "abort"}, writer.calls)
	})

	t.Run("returns error when received file size does not match request", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{
			FileSize: uint64(len(data) + 1),
		}

		writer := &mockWriter{}
		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "file size mismatch")
		assert.Contains(t, err.Error(), fmt.Sprintf("%d", len(data)+1))
		assert.Contains(t, err.Error(), fmt.Sprintf("%d", len(data)))

		assert.Equal(t, len(data), n)
		assert.Equal(t, data, writer.data)
		assert.Equal(t, []string{"abort"}, writer.calls)
	})

	t.Run("rejects data larger than the advertised file size before writing", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))
		stream, _, _ := newReceiveTestStream(incoming.Read, nil)
		transfer := newReceiveTestTransfer(stream)
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{FileSize: 5}

		writer := &mockWriter{}
		transfer.openWriter = func(string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.Error(t, err)
		assert.Contains(t, err.Error(), "file size exceeded")
		assert.Equal(t, 0, n)
		assert.Empty(t, writer.data)
		assert.Equal(t, []string{"abort"}, writer.calls)
	})

	t.Run("returns error when bytes written do not match bytes read", func(t *testing.T) {
		t.Parallel()

		data := "hello world"
		incoming := bytes.NewReader([]byte(data))

		stream, _, _ := newReceiveTestStream(incoming.Read, nil)

		var reports []event.Event
		transfer := newReceiveTestTransfer(stream, func(e event.Event) error {
			reports = append(reports, e)
			return nil
		})
		transfer.setId("short-write")
		transfer.state = receiveReceiving
		transfer.request = &models.TransferRequest{
			FileSize: uint64(len(data)),
			Sha256:   testChecksum([]byte(data)),
		}

		writer := &mockWriter{
			shortWrite: true,
		}

		transfer.openWriter = func(path string) (file.Writer, error) {
			return writer, nil
		}

		n, err := transfer.receiveData()

		require.ErrorIs(t, err, io.ErrShortWrite)

		assert.Equal(t, len(data)-1, n)
		assert.Equal(t, data[:len(data)-1], writer.data)
		assert.Equal(t, []string{"abort"}, writer.calls)
		assertProgressReports(t, reports, "short-write", metadata.TransferReceive, uint64(len(data)), uint64(len(data)-1))
	})
}

func TestRequestDuplicatedFileHandling(t *testing.T) {
	t.Parallel()

	t.Run("returns error when destination is empty", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)
		transfer := newReceiveTestTransfer(stream)

		err := transfer.requestDuplicatedFileHandling("")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "destination path is empty")
	})

	t.Run("emits duplicate file handling event", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)
		transfer := newReceiveTestTransfer(stream)
		transfer.setId("test-transfer-id")

		err := transfer.requestDuplicatedFileHandling("test/hello.txt")

		require.NoError(t, err)
	})
}

func TestDuplicatedFileHandlingDecision(t *testing.T) {
	t.Parallel()

	t.Run("submits decision and closes channel", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)
		transfer := newReceiveTestTransfer(stream)
		transfer.handleDupDestination = make(chan file.WriterCommitMode, 1)

		transfer.duplicatedFileHandlingDecision(file.WriteCommitReplace)

		mode, ok := <-transfer.handleDupDestination

		require.True(t, ok)
		assert.Equal(t, file.WriteCommitReplace, mode)

		_, ok = <-transfer.handleDupDestination
		assert.False(t, ok)
	})

	t.Run("only accepts first decision", func(t *testing.T) {
		t.Parallel()

		stream, _, _ := newReceiveTestStream(nil, nil)
		transfer := newReceiveTestTransfer(stream)
		transfer.handleDupDestination = make(chan file.WriterCommitMode, 1)

		transfer.duplicatedFileHandlingDecision(file.WriteCommitReplace)
		transfer.duplicatedFileHandlingDecision(file.WriteCommitRaise)

		mode, ok := <-transfer.handleDupDestination

		require.True(t, ok)
		assert.Equal(t, file.WriteCommitReplace, mode)

		_, ok = <-transfer.handleDupDestination
		assert.False(t, ok)
	})
}

func TestReceiveRun(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		version uint32
	}{
		{name: "missing protocol version"},
		{name: "unsupported protocol version", version: metadata.TransferProtocolVersion + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request := newValidReceiveRequest()
			request.ProtocolVersion = tc.version
			incoming := newReceiveTestInput(t, request, nil)
			stream, _, _ := newReceiveTestStream(incoming.Read, nil)
			transfer := newReceiveTestTransfer(stream, func(event.Event) error {
				t.Fatal("unsupported request must not prompt for approval")
				return nil
			})
			transfer.setId("transfer-123")
			result := transfer.run().(*ReceiveResult)

			require.ErrorContains(t, result.Err, "unsupported transfer request protocol version")
			assert.Nil(t, result.Response)
			assert.Equal(t, receiveError, transfer.state)
		})
	}

	t.Run("successful receive", func(t *testing.T) {
		t.Parallel()

		const (
			transferID = metadata.TransferId("transfer-123")
			fileData   = "hello"
		)

		request := newValidReceiveRequest()

		incoming := newReceiveTestInput(
			t,
			request,
			[]byte(fileData),
		)

		var outgoing bytes.Buffer

		stream, closed, closeCount := newReceiveTestStream(
			incoming.Read,
			outgoing.Write,
		)

		emitted := make(chan event.Event, 2)

		transfer := newReceiveTestTransfer(stream, func(got event.Event) error { emitted <- got; return nil })
		transfer.setId(transferID)

		resultCh := make(chan TransferResult, 1)

		go func() {
			resultCh <- transfer.run()
		}()

		// Wait for the application acceptance event.
		gotEvent := waitForReceiveEvent(t, emitted)

		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())

		payload, ok := gotEvent.Payload().(*RequestTransferAcceptancePayload)
		require.True(t, ok)
		assert.Equal(t, transferID, payload.TransferId)

		// Approve the transfer.
		transfer.userTransferAcceptanceDecision(TransferAccept)

		// Wait for the destination selection event.
		destinationEvent := waitForReceiveEvent(t, emitted)

		assert.Equal(t, RequestDownloadDestinationEvtName, destinationEvent.Name())

		destinationPayload, ok := destinationEvent.Payload().(*RequestDownloadDestinationPayload)
		require.True(t, ok)
		assert.Equal(t, transferID, destinationPayload.TransferId)

		destinationPath := filepath.Join(t.TempDir(), "hello.txt")

		require.NoError(t,
			transfer.userDownloadDestinationDecision(destinationPath),
		)

		result := waitForReceiveResult(t, resultCh)

		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.NoError(t, receiveResult.Err)
		assert.True(t, proto.Equal(request, receiveResult.Request))
		assert.True(t, receiveResult.Response.GetAccepted())
		assert.Equal(t, request.GetId(), receiveResult.Response.GetId())

		assert.Equal(t, destinationPath, receiveResult.DestinationPath)
		assert.True(t, filepath.IsAbs(receiveResult.DestinationPath))

		assert.Equal(t, receiveDone, transfer.state)
		assert.True(t, transfer.consumed)

		// Verify the response was written to the stream.
		response := &models.TransferResponse{}

		err := wire.ReadMessage(bytes.NewReader(outgoing.Bytes()), response)

		require.NoError(t, err)
		assert.True(t, response.GetAccepted())
		assert.Equal(t, uint32(metadata.TransferProtocolVersion), response.GetProtocolVersion())
		assert.Equal(t, request.GetId(), response.GetId())
	})

	t.Run("rejected receive", func(t *testing.T) {
		t.Parallel()

		request := newValidReceiveRequest()
		incoming := newReceiveTestInput(t, request, nil)

		var outgoing bytes.Buffer

		stream, closed, closeCount := newReceiveTestStream(
			incoming.Read,
			outgoing.Write,
		)

		emitted := make(chan event.Event, 2)

		transfer := newReceiveTestTransfer(stream, func(got event.Event) error { emitted <- got; return nil })
		transfer.setId("transfer-123")

		resultCh := make(chan TransferResult, 1)

		go func() {
			resultCh <- transfer.run()
		}()

		// Wait for acceptance request.
		gotEvent := waitForReceiveEvent(t, emitted)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())

		// Reject the transfer.
		transfer.userTransferAcceptanceDecision(TransferDecline)

		result := waitForReceiveResult(t, resultCh)

		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.NoError(t, receiveResult.Err)
		assert.False(t, receiveResult.Response.GetAccepted())
		assert.Empty(t, receiveResult.DestinationPath)
		assert.Equal(t, receiveDone, transfer.state)

		// No destination event should have been emitted.
		assert.Empty(t, emitted)

		response := &models.TransferResponse{}
		require.NoError(t, wire.ReadMessage(bytes.NewReader(outgoing.Bytes()), response))

		assert.False(t, response.GetAccepted())
		assert.Equal(t, uint32(metadata.TransferProtocolVersion), response.GetProtocolVersion())
	})

	t.Run("approval timeout aborts and closes stream", func(t *testing.T) {
		t.Parallel()

		request := newValidReceiveRequest()
		incoming := newReceiveTestInput(t, request, nil)
		var outgoing bytes.Buffer
		stream, closed, closeCount, aborted, getAbortCount := newReceiveTestStreamWithAbort(
			incoming.Read,
			outgoing.Write,
		)

		emitted := make(chan event.Event, 1)
		transfer := newReceiveTestTransferWithContext(
			stream,
			func(got event.Event) error {
				emitted <- got
				return nil
			},
			context.Background(),
			func() {},
			30*time.Millisecond,
		)
		transfer.setId("transfer-123")

		resultCh := make(chan TransferResult, 1)
		go func() {
			resultCh <- transfer.run()
		}()

		gotEvent := waitForReceiveEvent(t, emitted)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())

		result := waitForReceiveResult(t, resultCh)
		waitForReceiveChannel(t, aborted, "stream abort")
		waitForReceiveChannel(t, closed, "stream close")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)
		require.ErrorIs(t, receiveResult.Err, context.DeadlineExceeded)
		assert.Equal(t, receiveError, transfer.state)
		assert.Equal(t, 1, getAbortCount())
	})

	t.Run("approval timeout does not apply while receiving file data", func(t *testing.T) {
		t.Parallel()

		approvalTimeout := 30 * time.Millisecond
		request := newValidReceiveRequest()
		request.FileSize = 0
		request.Sha256 = testChecksum(nil)
		incoming := newReceiveTestInput(t, request, nil)
		blockingReader := &receiveBlockingReader{
			input:       incoming,
			readStarted: make(chan struct{}),
			releaseRead: make(chan struct{}),
		}

		var outgoing bytes.Buffer
		stream, closed, closeCount, aborted, getAbortCount := newReceiveTestStreamWithAbort(
			blockingReader.Read,
			outgoing.Write,
		)
		blockingReader.abortRead = aborted

		emitted := make(chan event.Event, 2)
		transfer := newReceiveTestTransferWithContext(
			stream,
			func(got event.Event) error {
				emitted <- got
				return nil
			},
			context.Background(),
			func() {},
			approvalTimeout,
		)
		transfer.setId("transfer-123")

		resultCh := make(chan TransferResult, 1)
		go func() {
			resultCh <- transfer.run()
		}()

		gotEvent := waitForReceiveEvent(t, emitted)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())
		transfer.userTransferAcceptanceDecision(TransferAccept)

		gotEvent = waitForReceiveEvent(t, emitted)
		assert.Equal(t, RequestDownloadDestinationEvtName, gotEvent.Name())

		require.NoError(t, transfer.userDownloadDestinationDecision(
			filepath.Join(t.TempDir(), "hello.txt"),
		))

		waitForReceiveChannel(t, blockingReader.readStarted, "file data read")

		select {
		case result := <-resultCh:
			require.FailNow(t, "receive completed before blocked read was released", "result: %#v", result)
		case <-time.After(approvalTimeout * 3):
		}

		assert.Zero(t, getAbortCount())

		close(blockingReader.releaseRead)

		result := waitForReceiveResult(t, resultCh)
		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)
		require.NoError(t, receiveResult.Err)
		assert.True(t, receiveResult.Response.GetAccepted())
		assert.Equal(t, receiveDone, transfer.state)
		assert.Zero(t, getAbortCount())
	})

	t.Run("missing transfer ID", func(t *testing.T) {
		t.Parallel()

		readCalled := false

		stream, closed, closeCount := newReceiveTestStream(
			func([]byte) (int, error) {
				readCalled = true
				return 0, io.EOF
			},
			nil,
		)

		transfer := newReceiveTestTransfer(stream)

		result := transfer.run()

		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.Error(t, receiveResult.Err)
		assert.Contains(t, receiveResult.Err.Error(), "id not set")
		assert.False(t, readCalled)
		assert.Equal(t, receiveError, transfer.state)
		assert.True(t, transfer.consumed)
	})

	t.Run("event publishing error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("event publishing failed")

		request := newValidReceiveRequest()
		incoming := newReceiveTestInput(t, request, nil)

		stream, closed, closeCount := newReceiveTestStream(
			incoming.Read,
			nil,
		)

		transfer := newReceiveTestTransfer(stream, func(event.Event) error { return expectedErr })
		transfer.setId("transfer-123")

		result := transfer.run()

		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.ErrorIs(t, receiveResult.Err, expectedErr)
		assert.Equal(t, receiveError, transfer.state)
	})

	t.Run("request read error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("stream read failed")

		stream, closed, closeCount := newReceiveTestStream(
			func([]byte) (int, error) {
				return 0, expectedErr
			},
			nil,
		)

		transfer := newReceiveTestTransfer(stream)
		transfer.setId("transfer-123")

		result := transfer.run()

		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.ErrorIs(t, receiveResult.Err, expectedErr)
		assert.Equal(t, receiveError, transfer.state)
	})

	t.Run("malformed request", func(t *testing.T) {
		t.Parallel()

		incoming := bytes.NewReader([]byte{
			0, 0, 0, 1, 0xff,
		})

		stream, closed, closeCount := newReceiveTestStream(
			incoming.Read,
			nil,
		)

		transfer := newReceiveTestTransfer(stream)
		transfer.setId("transfer-123")

		result := transfer.run()

		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.Error(t, receiveResult.Err)
		assert.Equal(t, receiveError, transfer.state)
	})

	t.Run("response write error", func(t *testing.T) {
		t.Parallel()

		expectedErr := errors.New("response write failed")

		request := newValidReceiveRequest()
		incoming := newReceiveTestInput(t, request, nil)

		stream, closed, closeCount := newReceiveTestStream(
			incoming.Read,
			func([]byte) (int, error) {
				return 0, expectedErr
			},
		)

		emitted := make(chan event.Event, 2)

		transfer := newReceiveTestTransfer(stream, func(got event.Event) error { emitted <- got; return nil })
		transfer.setId("transfer-123")

		resultCh := make(chan TransferResult, 1)

		go func() {
			resultCh <- transfer.run()
		}()

		// Acceptance request.
		waitForReceiveEvent(t, emitted)

		transfer.userTransferAcceptanceDecision(TransferAccept)

		// Destination request.
		waitForReceiveEvent(t, emitted)

		require.NoError(t,
			transfer.userDownloadDestinationDecision(
				filepath.Join(t.TempDir(), "hello.txt"),
			),
		)

		result := waitForReceiveResult(t, resultCh)

		waitForReceiveChannel(t, closed, "stream")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.ErrorIs(t, receiveResult.Err, expectedErr)
		assert.Equal(t, receiveError, transfer.state)
	})

	t.Run("parent cancellation interrupts file reception", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		request := newValidReceiveRequest()
		incoming := newReceiveTestInput(t, request, nil)

		blockingReader := &receiveBlockingReader{
			input:       incoming,
			readStarted: make(chan struct{}),
			releaseRead: make(chan struct{}),
		}

		var outgoing bytes.Buffer

		stream, closed, closeCount, aborted, getAbortCount :=
			newReceiveTestStreamWithAbort(
				blockingReader.Read,
				outgoing.Write,
			)

		blockingReader.abortRead = aborted

		emitted := make(chan event.Event, 2)

		transfer := newReceiveTestTransferWithContext(
			stream,
			func(got event.Event) error {
				emitted <- got
				return nil
			},
			ctx,
			cancel,
			time.Second,
		)
		transfer.setId("transfer-123")

		resultCh := make(chan TransferResult, 1)

		go func() {
			resultCh <- transfer.run()
		}()

		gotEvent := waitForReceiveEvent(t, emitted)
		assert.Equal(t, RequestTransferAcceptanceEvtName, gotEvent.Name())

		transfer.userTransferAcceptanceDecision(TransferAccept)

		gotEvent = waitForReceiveEvent(t, emitted)
		assert.Equal(t, RequestDownloadDestinationEvtName, gotEvent.Name())

		destinationPath := filepath.Join(t.TempDir(), "hello.txt")

		require.NoError(t, transfer.userDownloadDestinationDecision(destinationPath))

		waitForReceiveChannel(t, blockingReader.readStarted, "file data read")

		cancel()

		result := waitForReceiveResult(t, resultCh)

		waitForReceiveChannel(t, aborted, "stream abort")
		waitForReceiveChannel(t, closed, "stream close")
		assertReceiveStreamClosedOnce(t, closeCount)

		receiveResult, ok := result.(*ReceiveResult)
		require.True(t, ok)

		require.ErrorIs(t, receiveResult.Err, context.Canceled)
		assert.True(t, receiveResult.Response.GetAccepted())
		assert.Equal(t, destinationPath, receiveResult.DestinationPath)
		assert.Equal(t, receiveError, transfer.state)
		assert.Equal(t, 1, getAbortCount())
	})
}
