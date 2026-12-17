package node

import (
	"airlink/internal/event"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type nodeTestEventPayload struct {
	Message string `json:"message"`
}

func TestNodeEventManagerLifecycle(t *testing.T) {
	t.Parallel()

	internalEvent, err := event.NewEvent("node.test", &nodeTestEventPayload{})
	require.NoError(t, err)

	var node *P2PNode
	require.True(t, t.Run("accepts events after start", func(t *testing.T) {
		node = newStartedTestNode(t)
		require.NotNil(t, node.nodeEventManager)
		require.NotSame(t, node.appEventManager, node.nodeEventManager)
		require.Error(t, node.nodeEventManager.RegisterEventHandler(func(event.Event) error {
			return nil
		}), "the constructor must register the node handler")

		emitted := make(chan error, 1)
		go func() {
			emitted <- node.nodeEventManager.EmitEvent(internalEvent)
		}()
		select {
		case err := <-emitted:
			require.NoError(t, err)
		case <-time.After(nodeTestTimeout):
			t.Fatal("node event listener did not start")
		}
	}))

	require.ErrorIs(t, node.nodeEventManager.EmitEvent(internalEvent), event.ErrManagerClosed)
}

func TestRegisterEventHandler(t *testing.T) {
	t.Parallel()

	t.Run("receives emitted event", func(t *testing.T) {
		t.Parallel()

		node := newStartedTestNode(t)

		received := make(chan event.Event, 1)

		err := node.RegisterEventHandler(func(e event.Event) error {
			received <- e
			return nil
		})

		require.NoError(t, err)

		expectedEvent, err := event.NewEvent(
			"node.test",
			&nodeTestEventPayload{
				Message: "hello",
			},
		)
		require.NoError(t, err)

		err = node.appEventManager.EmitEvent(expectedEvent)
		require.NoError(t, err)

		select {
		case got := <-received:
			assert.Equal(t, expectedEvent.Name(), got.Name())

			payload, ok := got.Payload().(*nodeTestEventPayload)
			require.True(t, ok)

			assert.Equal(t, "hello", payload.Message)

		case <-time.After(nodeTestTimeout):
			t.Fatal("timed out waiting for registered event handler")
		}
	})
}
