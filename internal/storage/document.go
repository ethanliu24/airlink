package storage

import (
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
	mu         sync.Mutex
}

func (d *Document[T]) Read() (T, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return d.read()
}

func (d *Document[T]) read() (T, error) {
	var zero T

	reader, err := d.openReader(d.path)
	if err != nil {
		return zero, fmt.Errorf("open storage document %q: %w", d.path, err)
	}

	defer reader.Close()

	return d.codec.Decode(reader)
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
	}, nil
}
