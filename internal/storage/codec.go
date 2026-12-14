package storage

import "io"

type Codec[T any] interface {
	Encode(w io.Writer, data *T) error
	Decode(r io.Reader) (*T, error)
}
