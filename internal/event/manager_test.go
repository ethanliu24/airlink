package event

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test with this too: go test -race ./internal/event -count=10

const managerTestTimeout = 2 * time.Second

type testEventPayload struct {
	Value string
}

func newTestEvent(t *testing.T, name string) Event {
	t.Helper()

	event, err := NewEvent(name, &testEventPayload{
		Value: "test",
	})
	require.NoError(t, err)

	return event
}

func TestNewManager(t *testing.T) {
	t.Parallel()

	manager := NewManager(context.Background(), nil)
	manager.RegisterEventHandler(func(Event) error { return nil })

	require.NotNil(t, manager)
	require.NotNil(t, manager.bus)
	require.NotNil(t, manager.handler)
	require.NotNil(t, manager.done)

	assert.NotNil(t, manager.bus.Events())
}

func TestEmitEvent(t *testing.T) {
	t.Parallel()

	handled := make(chan Event, 1)

	manager := NewManager(context.Background(), nil)
	manager.RegisterEventHandler(func(event Event) error {
		handled <- event
		return nil
	})

	manager.StartListening()
	defer manager.CleanUp()

	expectedEvent := newTestEvent(t, "test.event")

	err := manager.EmitEvent(expectedEvent)
	require.NoError(t, err)

	select {
	case got := <-handled:
		assert.Equal(t, expectedEvent.Name(), got.Name())
		assert.Equal(t, expectedEvent.Payload(), got.Payload())

	case <-time.After(managerTestTimeout):
		t.Fatal("timed out waiting for event")
	}
}

func TestStartListening(t *testing.T) {
	t.Parallel()

	firstEvent := newTestEvent(t, "first.event")
	secondEvent := newTestEvent(t, "second.event")

	firstStarted := make(chan struct{})
	secondStarted := make(chan struct{})
	releaseFirst := make(chan struct{})

	var releaseOnce sync.Once

	release := func() {
		releaseOnce.Do(func() {
			close(releaseFirst)
		})
	}

	manager := NewManager(context.Background(), nil)
	manager.RegisterEventHandler(func(event Event) error {
		switch event.Name() {
		case "first.event":
			close(firstStarted)
			<-releaseFirst

		case "second.event":
			close(secondStarted)
		}

		return nil
	})

	defer func() {
		release()
		manager.CleanUp()
	}()

	// Starting multiple times must not create multiple listeners.
	manager.StartListening()
	manager.StartListening()
	manager.StartListening()

	require.NoError(t, manager.EmitEvent(firstEvent))

	select {
	case <-firstStarted:
	case <-time.After(managerTestTimeout):
		t.Fatal("first event handler did not start")
	}

	// Publish another event while the first handler is blocked.
	secondEmitDone := make(chan error, 1)

	go func() {
		secondEmitDone <- manager.EmitEvent(secondEvent)
	}()

	// The second handler must not run concurrently with the first.
	select {
	case <-secondStarted:
		t.Fatal("second event was handled concurrently")
	case <-time.After(100 * time.Millisecond):
	}

	release()

	select {
	case err := <-secondEmitDone:
		require.NoError(t, err)
	case <-time.After(managerTestTimeout):
		t.Fatal("second event could not be emitted")
	}

	select {
	case <-secondStarted:
	case <-time.After(managerTestTimeout):
		t.Fatal("second event handler did not start")
	}
}

func TestManagerCleanup(t *testing.T) {
	t.Parallel()

	handlerStarted := make(chan struct{})
	releaseHandler := make(chan struct{})

	manager := NewManager(context.Background(), nil)
	manager.RegisterEventHandler(func(Event) error {
		close(handlerStarted)
		<-releaseHandler
		return nil
	})

	manager.StartListening()

	require.NoError(t, manager.EmitEvent(newTestEvent(t, "test.event")))

	select {
	case <-handlerStarted:
	case <-time.After(managerTestTimeout):
		t.Fatal("event handler did not start")
	}

	cleanupDone := make(chan struct{})

	go func() {
		manager.CleanUp()
		close(cleanupDone)
	}()

	// Cleanup must wait for the active handler.
	select {
	case <-cleanupDone:
		t.Fatal("cleanup returned before handler finished")
	case <-time.After(100 * time.Millisecond):
	}

	close(releaseHandler)

	select {
	case <-cleanupDone:
	case <-time.After(managerTestTimeout):
		t.Fatal("cleanup did not finish")
	}

	// Cleanup should be safe to call more than once.
	assert.NotPanics(t, func() {
		manager.CleanUp()
	})
}

func TestManagerCleanupBeforeStart(t *testing.T) {
	t.Parallel()

	manager := NewManager(context.Background(), nil)
	manager.RegisterEventHandler(func(Event) error { return nil })

	assert.NotPanics(t, func() {
		manager.CleanUp()
	})

	// Starting after cleanup must not start another listener.
	manager.StartListening()

	select {
	case <-manager.done:
	case <-time.After(managerTestTimeout):
		t.Fatal("listener did not terminate")
	}

	err := manager.EmitEvent(newTestEvent(t, "test.event"))
	assert.ErrorIs(t, err, ErrManagerClosed)
}

func TestEmitEventAfterCleanup(t *testing.T) {
	t.Parallel()

	manager := NewManager(context.Background(), nil)
	manager.RegisterEventHandler(func(Event) error { return nil })

	manager.StartListening()
	manager.CleanUp()

	err := manager.EmitEvent(newTestEvent(t, "test.event"))

	assert.ErrorIs(t, err, ErrManagerClosed)
}

func TestConcurrentEmitEventAndCleanup(t *testing.T) {
	t.Parallel()

	const publisherCount = 100

	var (
		handledCount  atomic.Int32
		acceptedCount atomic.Int32
	)

	manager := NewManager(context.Background(), nil)
	manager.RegisterEventHandler(func(Event) error {
		handledCount.Add(1)
		return nil
	})

	manager.StartListening()

	event := newTestEvent(t, "test.concurrent")

	var publishers sync.WaitGroup
	publishers.Add(publisherCount)

	start := make(chan struct{})

	for range publisherCount {
		go func() {
			defer publishers.Done()

			<-start

			err := manager.EmitEvent(event)

			switch {
			case err == nil:
				acceptedCount.Add(1)

			case errors.Is(err, ErrManagerClosed):
				// Cleanup won the race.
				// Rejecting this event is expected.

			default:
				t.Errorf("unexpected EmitEvent error: %v", err)
			}
		}()
	}

	cleanupDone := make(chan struct{})

	go func() {
		<-start
		manager.CleanUp()
		close(cleanupDone)
	}()

	// Start publishers and cleanup concurrently.
	close(start)

	publishers.Wait()

	select {
	case <-cleanupDone:
	case <-time.After(managerTestTimeout):
		t.Fatal("cleanup did not finish")
	}

	// Every accepted event must have been handled.
	assert.Equal(
		t,
		acceptedCount.Load(),
		handledCount.Load(),
	)
}

func TestRegisterEventHandler(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		buf := make(chan int, 1)
		manager := NewManager(context.Background(), nil)
		manager.RegisterEventHandler(func(Event) error {
			buf <- 1
			return nil
		})

		event, err := NewEvent("test", &testEventPayload{})
		require.NoError(t, err)

		err = manager.handler.handleEvent(event)

		require.NoError(t, err)
		assert.Equal(t, 1, <-buf)
	})
}

func TestFailedHandlerDoesNotStopDispatch(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil)).With("manager_role", "app")
	manager := NewManager(context.Background(), logger, "known.failure")
	delivered := make(chan struct{})

	require.NoError(t, manager.RegisterEventHandler(func(e Event) error {
		if e.Name() == "next" {
			close(delivered)
			return nil
		}

		return errors.New("private handler error")
	}))

	manager.StartListening()
	defer manager.CleanUp()

	require.NoError(t, manager.EmitEvent(newTestEvent(t, "known.failure")))
	require.NoError(t, manager.EmitEvent(newTestEvent(t, "private event name")))
	require.NoError(t, manager.EmitEvent(newTestEvent(t, "next")))

	select {
	case <-delivered:
	case <-time.After(managerTestTimeout):
		t.Fatal("subsequent event was not handled")
	}

	manager.CleanUp()

	decoder := json.NewDecoder(&output)
	for _, name := range []string{"known.failure", "unknown"} {
		var record map[string]any
		require.NoError(t, decoder.Decode(&record))
		assert.Equal(t, "ERROR", record["level"])
		assert.Equal(t, "app", record["manager_role"])
		assert.Equal(t, "event", record["component"])
		assert.Equal(t, "dispatch", record["op"])
		assert.Equal(t, "event_handler_failed", record["code"])
		assert.Equal(t, name, record["event"])
		assert.NotContains(t, record, "err")
	}

	require.ErrorIs(t, decoder.Decode(new(any)), io.EOF)
}

func TestManagerRegistrationDuringDispatch(t *testing.T) {
	t.Parallel()

	manager := NewManager(context.Background(), nil)
	manager.StartListening()
	defer manager.CleanUp()

	message := newTestEvent(t, "test")
	require.ErrorIs(t, manager.EmitEvent(message), ErrHandlerNotRegistered)
	require.Error(t, manager.RegisterEventHandler(nil))

	handled := make(chan struct{})
	start := make(chan struct{})
	results := make(chan error, 2)
	emitted := make(chan error, 1)

	for range 2 {
		go func() {
			<-start
			results <- manager.RegisterEventHandler(func(Event) error {
				select {
				case <-handled:
				default:
					close(handled)
				}
				return nil
			})
		}()
	}

	go func() {
		<-start
		emitted <- manager.EmitEvent(message)
	}()

	close(start)

	var registered int
	for range 2 {
		select {
		case err := <-results:
			if err == nil {
				registered++
			}
		case <-time.After(managerTestTimeout):
			t.Fatal("registration did not finish")
		}
	}

	require.Equal(t, 1, registered)
	select {
	case err := <-emitted:
		if errors.Is(err, ErrHandlerNotRegistered) {
			require.NoError(t, manager.EmitEvent(message))
		} else {
			require.NoError(t, err)
		}
	case <-time.After(managerTestTimeout):
		t.Fatal("emission did not finish")
	}

	select {
	case <-handled:
	case <-time.After(managerTestTimeout):
		t.Fatal("registered callback did not run")
	}
}

func TestCleanupReleasesEmitterBeforeActiveHandlerReturns(t *testing.T) {
	t.Parallel()

	manager := NewManager(context.Background(), nil)
	handlerStarted := make(chan struct{})
	release := make(chan struct{})
	defer close(release)

	require.NoError(t, manager.RegisterEventHandler(func(Event) error {
		close(handlerStarted)
		<-release
		return nil
	}))

	manager.StartListening()
	message := newTestEvent(t, "test")
	require.NoError(t, manager.EmitEvent(message))

	select {
	case <-handlerStarted:
	case <-time.After(managerTestTimeout):
		t.Fatal("handler did not start")
	}

	publishing := make(chan struct{})
	emitted := make(chan error, 1)
	go func() {
		close(publishing)
		emitted <- manager.EmitEvent(message)
	}()

	<-publishing
	cleaned := make(chan struct{})
	go func() {
		manager.CleanUp()
		close(cleaned)
	}()

	select {
	case err := <-emitted:
		require.ErrorIs(t, err, ErrManagerClosed)
	case <-time.After(managerTestTimeout):
		t.Fatal("shutdown did not release the emitter")
	}

	select {
	case <-cleaned:
		t.Fatal("cleanup returned before the active handler")
	default:
	}
}
