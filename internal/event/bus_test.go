package event

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBusLifecycle(t *testing.T) {
	t.Parallel()

	t.Run("successfully adds and gets events sequentially using a goroutine", func(t *testing.T) {
		t.Parallel()

		b := newBus()
		mockPayload := &testPayload{id: 99}
		mockEvent, err := NewEvent("test.event", mockPayload)
		require.NoError(t, err)

		emitted := make(chan error, 1)
		go func() { emitted <- b.addEvent(context.Background(), mockEvent) }()

		receivedEvent := <-b.Events()
		require.NotNil(t, receivedEvent)
		assert.Equal(t, mockEvent.Name(), receivedEvent.Name())
		assert.Equal(t, mockEvent.Payload(), receivedEvent.Payload())
		require.NoError(t, <-emitted)
	})

	t.Run("releases a sender on cleanup", func(t *testing.T) {
		t.Parallel()

		b := newBus()
		mockEvent := newTestEvent(t, "test.event")

		started := make(chan struct{})
		emitted := make(chan error, 1)

		go func() {
			close(started)
			emitted <- b.addEvent(context.Background(), mockEvent)
		}()

		<-started
		b.cleanUp()

		select {
		case err := <-emitted:
			require.ErrorIs(t, err, ErrManagerClosed)
		case <-time.After(managerTestTimeout):
			t.Fatal("sender remained blocked after cleanup")
		}
	})

	t.Run("rejects events after cleanup", func(t *testing.T) {
		t.Parallel()

		b := newBus()
		b.cleanUp()

		mockPayload := &testPayload{id: 100}
		mockEvent, err := NewEvent("test.event", mockPayload)
		require.NoError(t, err)

		require.ErrorIs(t, b.addEvent(context.Background(), mockEvent), ErrManagerClosed)
	})

	t.Run("releases a sender when publication is canceled", func(t *testing.T) {
		t.Parallel()

		b := newBus()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		e := newTestEvent(t, "test.event")
		emitted := make(chan error, 1)
		go func() { emitted <- b.addEvent(ctx, e) }()
		cancel()

		select {
		case err := <-emitted:
			require.ErrorIs(t, err, ErrManagerClosed)
		case <-time.After(managerTestTimeout):
			t.Fatal("canceled publisher did not return")
		}
		require.False(t, b.isClosed())
	})
}
