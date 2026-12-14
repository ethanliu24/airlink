package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"airlink/internal/metadata"
)

type Document[T any] struct {
	path  string
	codec Codec[T]
	mu    sync.Mutex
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
		path:  path,
		codec: codec,
	}, nil
}
