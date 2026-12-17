package event

import (
	"errors"
	"sync"
)

var ErrHandlerNotRegistered = errors.New("event handler has not been registered")

// EventHandlerFunc runs on the manager's listener. It must return promptly and
// must not synchronously emit to or clean up its own manager.
type EventHandlerFunc func(Event) error

type handler struct {
	mu     sync.RWMutex
	handle EventHandlerFunc
}

func (h *handler) callback() EventHandlerFunc {
	h.mu.RLock()
	defer h.mu.RUnlock()

	return h.handle
}

func (h *handler) handleEvent(event Event) error {
	callback := h.callback()
	if callback == nil {
		return ErrHandlerNotRegistered
	}

	return callback(event)
}

func (h *handler) register(callback EventHandlerFunc) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.handle != nil {
		return errors.New("event handler already registered, cannot replace handler callback")
	}

	if callback == nil {
		return errors.New("event handler callback is nil")
	}

	h.handle = callback

	return nil
}
