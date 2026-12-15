package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

type JSONCodec[T any] struct {
	Version int
}

type jsonDocument[T any] struct {
	Version int `json:"version"`
	Data    T   `json:"data"`
}

func (c *JSONCodec[T]) Encode(w io.Writer, data *T) error {
	if c.Version < 1 {
		return fmt.Errorf("invalid JSON codec version %d", c.Version)
	}

	if data == nil {
		return errors.New("encode JSON document: nil value")
	}

	encoded, err := json.Marshal(jsonDocument[*T]{Version: c.Version, Data: data})
	if err != nil {
		return fmt.Errorf("encode JSON document: %w", err)
	}

	n, err := w.Write(encoded)
	if err != nil {
		return fmt.Errorf("write JSON document: %w", err)
	}

	if n != len(encoded) {
		return io.ErrShortWrite
	}

	return nil
}

func (c *JSONCodec[T]) Decode(r io.Reader) (*T, error) {
	if c.Version < 1 {
		return nil, fmt.Errorf("invalid JSON codec version %d", c.Version)
	}

	dec := json.NewDecoder(r)
	var doc jsonDocument[json.RawMessage]

	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode JSON document: %w", err)
	}

	if doc.Version != c.Version {
		return nil, fmt.Errorf("unsupported JSON document version %d, expected %d", doc.Version, c.Version)
	}

	if len(doc.Data) == 0 {
		return nil, errors.New("JSON document has no data field")
	}

	if _, err := dec.Token(); err == nil {
		return nil, errors.New("unexpected content after JSON document")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("read after JSON document: %w", err)
	}

	var data T
	if err := json.Unmarshal(doc.Data, &data); err != nil {
		return nil, fmt.Errorf("decode JSON document data: %w", err)
	}

	return &data, nil
}
