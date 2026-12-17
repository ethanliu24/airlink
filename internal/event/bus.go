package event

import (
	"context"
	"sync"
)

type bus struct {
	queue    chan Event
	closing  chan struct{}
	stopOnce sync.Once
}

func (b *bus) isClosed() bool {
	select {
	case <-b.closing:
		return true
	default:
		return false
	}
}

func (b *bus) addEvent(ctx context.Context, event Event) error {
	if b.isClosed() || ctx.Err() != nil {
		return ErrManagerClosed
	}

	select {
	case b.queue <- event:
		return nil
	case <-b.closing:
		return ErrManagerClosed
	case <-ctx.Done():
		return ErrManagerClosed
	}
}

func (b *bus) Events() <-chan Event {
	return b.queue
}

func (b *bus) cleanUp() {
	b.stopOnce.Do(func() {
		close(b.closing)
	})
}

func newBus() *bus {
	return &bus{
		queue:   make(chan Event),
		closing: make(chan struct{}),
	}
}
