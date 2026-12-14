package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"airlink/internal/file"
	"airlink/internal/metadata"
)

type Document[T any] struct {
	path  string
	codec Codec[T]

	openReader file.OpenReaderFunc
	openWriter file.OpenWriterFunc
	mu         sync.Mutex
}

type DocumentUpdateFunc[T any] func(data *T) error

func (d *Document[T]) Read() (T, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.read()
}

func (d *Document[T]) read() (T, error) {
	var zero T

	reader, err := d.openReader(d.path)
	if err != nil {
		return zero, fmt.Errorf("open read for storage document %q: %w", d.path, err)
	}

	defer reader.Close()

	return d.codec.Decode(reader)
}

func (d *Document[T]) Write(data T) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.write(data)
}

func (d *Document[T]) write(data T) error {
	writer, err := d.openWriter(d.path)
	if err != nil {
		return fmt.Errorf("open write for storage document %q: %w", d.path, err)
	}

	err = d.codec.Encode(writer, data)
	if err != nil {
		return errors.Join(fmt.Errorf("encode storage document %q: %w", d.path, err), writer.Abort())
	}

	err = writer.Close()
	if  err != nil {
		return errors.Join(fmt.Errorf("close staged storage document %q: %w", d.path, err), writer.Abort())
	}

	err = writer.Commit(file.WriteCommitReplace)
	if err != nil {
		return errors.Join(fmt.Errorf("commit storage document %q: %w", d.path, err), writer.Abort())
	}

	return nil
}

func (d *Document[T]) Update(updateCb DocumentUpdateFunc[T]) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	data, err := d.read()
	if err != nil {
		return err
	}

	err = updateCb(&data)
	if err != nil {
		return err
	}

	err = d.write(data)
	if err != nil {
		return err
	}

	return nil
}

func OpenDocument[T any](name string, codec Codec[T]) (*Document[T], error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) == "." {
		return nil, fmt.Errorf("invalid storage document name %q", name)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("resolve storage home directory: %w", err)
	}

	path, err := filepath.Abs(filepath.Join(home, metadata.StorageDirectoryName, name))
	if err != nil {
		return nil, fmt.Errorf("resolve storage document path: %w", err)
	}

	return &Document[T]{
		path:       path,
		codec:      codec,
		openReader: file.OpenReader,
		openWriter: file.OpenWriter,
	}, nil
}
