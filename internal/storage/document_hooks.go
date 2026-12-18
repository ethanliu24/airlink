package storage

import (
	"errors"
	"fmt"
)

type DocumentHookFunc[T any] func(data *T) error

// AfterWriteHookError indicates that the document was committed successfully,
// but its after-write callback failed.
type AfterWriteHookError struct {
	Path string
	Err  error
}

func (e *AfterWriteHookError) Error() string {
	return fmt.Sprintf("storage document %q committed, but after write hook failed: %v", e.Path, e.Err)
}

func (e *AfterWriteHookError) Unwrap() error {
	return e.Err
}

func (d *Document[T]) BeforeWriteHook(cb DocumentHookFunc[T]) error {
	if cb == nil {
		return errors.New("storage document before write hook registration callback empty")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.beforeWrite = cb
	return nil
}

func (d *Document[T]) AfterWriteHook(cb DocumentHookFunc[T]) error {
	if cb == nil {
		return errors.New("storage document after write hook registration callback empty")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.afterWrite = cb
	return nil
}

func (d *Document[T]) runBeforeWriteHook(data *T) error {
	if d.beforeWrite != nil {
		if err := d.beforeWrite(data); err != nil {
			return fmt.Errorf("before write hook for storage document %q: %w", d.path, err)
		}
	}

	return nil
}

func (d *Document[T]) runAfterWriteHook(data *T) error {
	if d.afterWrite != nil {
		if err := d.afterWrite(data); err != nil {
			return &AfterWriteHookError{Path: d.path, Err: err}
		}
	}

	return nil
}
