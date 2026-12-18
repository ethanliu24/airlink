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

// AfterCreateHookError indicates that the document was created successfully,
// but its after-create callback failed.
type AfterCreateHookError struct {
	Path string
	Err  error
}

func (e *AfterCreateHookError) Error() string {
	return fmt.Sprintf("storage document %q committed, but after create hook failed: %v", e.Path, e.Err)
}

func (e *AfterCreateHookError) Unwrap() error {
	return e.Err
}

func (d *Document[T]) ValidateHook(cb DocumentHookFunc[T]) error {
	if cb == nil {
		return errors.New("storage document validate hook registration callback empty")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.validate = cb
	return nil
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

func (d *Document[T]) BeforeCreateHook(cb DocumentHookFunc[T]) error {
	if cb == nil {
		return errors.New("storage document before create hook registration callback empty")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.beforeCreate = cb
	return nil
}

func (d *Document[T]) AfterCreateHook(cb DocumentHookFunc[T]) error {
	if cb == nil {
		return errors.New("storage document after create hook registration callback empty")
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.afterCreate = cb
	return nil
}

func (d *Document[T]) runValidateHook(data *T) error {
	if d.validate != nil {
		if err := d.validate(data); err != nil {
			return fmt.Errorf("validate storage document %q: %w", d.path, err)
		}
	}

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

func (d *Document[T]) runBeforeCreateHook(data *T) error {
	if d.beforeCreate != nil {
		if err := d.beforeCreate(data); err != nil {
			return fmt.Errorf("before create hook for storage document %q: %w", d.path, err)
		}
	}

	return nil
}

func (d *Document[T]) runAfterCreateHook(data *T) error {
	if d.afterCreate != nil {
		if err := d.afterCreate(data); err != nil {
			return &AfterCreateHookError{Path: d.path, Err: err}
		}
	}

	return nil
}
