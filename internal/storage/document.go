package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"airlink/internal/file"
	"airlink/internal/metadata"
)

type Document[T any] struct {
	DefaultValue *T

	path  string
	codec Codec[T]

	openReader   file.OpenReaderFunc
	openWriter   file.OpenWriterFunc
	beforeWrite  DocumentHookFunc[T]
	validate     DocumentHookFunc[T]
	afterWrite   DocumentHookFunc[T]
	beforeCreate DocumentHookFunc[T]
	afterCreate  DocumentHookFunc[T]

	mu sync.Mutex
}

type DocumentUpdateFunc[T any] func(data *T) error

func (d *Document[T]) Read() (*T, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	data, missing, err := d.read()
	if !missing || d.DefaultValue == nil {
		return data, err
	}

	data = d.DefaultValue
	if d.beforeWrite != nil || d.afterWrite != nil || d.beforeCreate != nil || d.afterCreate != nil {
		data, err = d.copyDefault()
		if err != nil {
			return nil, err
		}
	}

	// Only a cleanly discarded duplicate means another writer won.
	if err := d.write(data, file.WriteCommitRaise); err != nil && err != os.ErrExist {
		return nil, err
	}

	data, _, err = d.read()
	return data, err
}

func (d *Document[T]) read() (data *T, missing bool, err error) {
	reader, err := d.openReader(d.path)
	if err != nil {
		return nil, errors.Is(err, os.ErrNotExist), fmt.Errorf("open read for storage document %q: %w", d.path, err)
	}

	defer reader.Close()

	data, err = d.decode(reader)
	if err != nil {
		return data, false, err
	}
	if err := d.runValidateHook(data); err != nil {
		return nil, false, err
	}
	return data, false, nil
}

func (d *Document[T]) decode(reader io.Reader) (*T, error) {
	data, err := d.codec.Decode(reader)
	if err == nil && data == nil {
		return nil, fmt.Errorf("decode storage document %q: codec returned a nil value", d.path)
	}

	return data, err
}

func (d *Document[T]) copyDefault() (*T, error) {
	var encoded bytes.Buffer
	if err := d.codec.Encode(&encoded, d.DefaultValue); err != nil {
		return nil, fmt.Errorf("copy default for storage document %q: %w", d.path, err)
	}

	data, err := d.decode(&encoded)
	if err != nil {
		return nil, fmt.Errorf("copy default for storage document %q: %w", d.path, err)
	}

	return data, nil
}

func (d *Document[T]) Write(data *T) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.write(data, file.WriteCommitReplace)
}

// Create publishes data only if the document is absent, returning os.ErrExist
// if another writer has already created it.
func (d *Document[T]) Create(data *T) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.write(data, file.WriteCommitRaise)
}

func (d *Document[T]) write(data *T, mode file.WriterCommitMode) error {
	if data == nil {
		return fmt.Errorf("write storage document %q: nil value", d.path)
	}

	if err := d.runBeforeWriteHook(data); err != nil {
		return err
	}
	if mode == file.WriteCommitRaise {
		if err := d.runBeforeCreateHook(data); err != nil {
			return err
		}
	}
	
	if err := d.runValidateHook(data); err != nil {
		return err
	}

	writer, err := d.openWriter(d.path)
	if err != nil {
		return fmt.Errorf("open write for storage document %q: %w", d.path, err)
	}

	err = d.codec.Encode(writer, data)
	if err != nil {
		return errors.Join(fmt.Errorf("encode storage document %q: %w", d.path, err), writer.Abort())
	}

	err = writer.Close()
	if err != nil {
		return errors.Join(fmt.Errorf("close staged storage document %q: %w", d.path, err), writer.Abort())
	}

	err = writer.Commit(mode)
	if err != nil {
		if mode == file.WriteCommitRaise && errors.Is(err, file.DuplicateFileFound) {
			if abortErr := writer.Abort(); abortErr != nil {
				return errors.Join(os.ErrExist, abortErr)
			}
			return os.ErrExist
		}
		return errors.Join(fmt.Errorf("commit storage document %q: %w", d.path, err), writer.Abort())
	}

	if mode == file.WriteCommitRaise {
		if err := d.runAfterCreateHook(data); err != nil {
			return err
		}
	}
	return d.runAfterWriteHook(data)
}

// Update applies updateCb to the current document or a copy of its configured
// default if the file is missing. If another writer creates the file first,
// updateCb is called again with that file's contents.
func (d *Document[T]) Update(updateCb DocumentUpdateFunc[T]) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	data, missing, err := d.read()
	if missing && d.DefaultValue != nil {
		data, err = d.copyDefault()
		if err != nil {
			return err
		}

		if err := updateCb(data); err != nil {
			return err
		}

		if err := d.write(data, file.WriteCommitRaise); err != os.ErrExist {
			return err
		}

		data, _, err = d.read()
	}

	if err != nil {
		return err
	}

	err = updateCb(data)
	if err != nil {
		return err
	}

	return d.write(data, file.WriteCommitReplace)
}

// DeleteIf removes an existing document only if its contents still match.
// The mutex serializes operations through this handle only.
func (d *Document[T]) DeleteIf(matches func(*T) bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	current, _, err := d.read()
	if err != nil {
		return err
	}

	if !matches(current) {
		return fmt.Errorf("refusing to delete changed storage document %q", d.path)
	}

	return os.Remove(d.path)
}

func (d *Document[T]) Exists() bool {
	info, err := os.Stat(d.path)
	return err == nil && info.Mode().IsRegular()
}

func OpenDocument[T any](name string, codec Codec[T], defaultValue *T) (*Document[T], error) {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}

	return OpenDocumentIn(filepath.Join(configDir, metadata.StorageDirectoryName), name, codec, defaultValue)
}

// OpenDocumentIn stores a document relative to an application-provided directory.
// TODO: Pass the app's sandbox directory here from Android and iOS clients.
func OpenDocumentIn[T any](dir, name string, codec Codec[T], defaultValue *T) (*Document[T], error) {
	if !filepath.IsAbs(dir) {
		return nil, fmt.Errorf("storage directory must be absolute: %q", dir)
	}

	if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
		return nil, fmt.Errorf("invalid storage document name %q", name)
	}

	path := filepath.Join(dir, name)
	return &Document[T]{
		path:         path,
		codec:        codec,
		DefaultValue: defaultValue,
		openReader:   file.OpenReader,
		openWriter:   file.OpenStorageWriter,
	}, nil
}
