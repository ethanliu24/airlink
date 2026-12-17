package event

import (
	"airlink/internal/logging"
	"context"
	"errors"
	"log/slog"
	"sync"
)

type Manager struct {
	publishCtx  context.Context
	logger      *slog.Logger
	bus         *bus
	handler     *handler
	knownEvents map[string]struct{}

	startOnce sync.Once
	done      chan struct{}
}

var ErrManagerClosed = errors.New("event manager is closed")

type EmitEventFunc func(Event) error

// EmitEvent waits for the listener to accept the event for dispatch.
func (m *Manager) EmitEvent(event Event) error {
	if m.bus.isClosed() || m.publishCtx.Err() != nil {
		return ErrManagerClosed
	}

	if m.handler.callback() == nil {
		return ErrHandlerNotRegistered
	}

	if event == nil {
		return errors.New("event is nil")
	}

	return m.bus.addEvent(m.publishCtx, event)
}

func (m *Manager) RegisterEventHandler(handler EventHandlerFunc) error {
	return m.handler.register(handler)
}

func (m *Manager) listen() {
	defer close(m.done)

	for !m.bus.isClosed() {
		select {
		case <-m.bus.closing:
			return
		case event := <-m.bus.Events():
			if err := m.handler.handleEvent(event); err != nil {
				name := event.Name()
				if _, known := m.knownEvents[name]; !known {
					name = "unknown"
				}

				logging.Failure(m.logger, slog.LevelError, "Event handler failed",
					"dispatch", "event_handler_failed", err, slog.String("event", name))
			}
		}
	}
}

func (m *Manager) StartListening() {
	m.startOnce.Do(func() {
		go m.listen()
	})
}

func (m *Manager) CleanUp() {
	m.bus.cleanUp()

	m.startOnce.Do(func() {
		close(m.done)
	})

	<-m.done
}

func NewManager(publishCtx context.Context, logger *slog.Logger, eventNames ...string) *Manager {
	knownEvents := make(map[string]struct{}, len(eventNames))
	for _, name := range eventNames {
		knownEvents[name] = struct{}{}
	}

	return &Manager{
		publishCtx:  publishCtx,
		logger:      logging.Component(logger, "event"),
		bus:         newBus(),
		handler:     &handler{},
		knownEvents: knownEvents,
		done:        make(chan struct{}),
	}
}
