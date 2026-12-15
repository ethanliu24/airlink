package storage

import (
	"bytes"
	"encoding/pem"
	"errors"
	"io"
)

// PEMCodec stores one standard PEM block per document.
type PEMCodec struct{}

func (PEMCodec) Encode(w io.Writer, block *pem.Block) error {
	if block == nil {
		return errors.New("encode PEM document: nil block")
	}

	data := pem.EncodeToMemory(block)
	if data == nil {
		return errors.New("encode PEM document: invalid block")
	}

	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}

	return err
}

func (PEMCodec) Decode(r io.Reader) (*pem.Block, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}

	// pem.Decode skips leading text and malformed blocks.
	data = bytes.TrimSpace(data)
	if !bytes.HasPrefix(data, []byte("-----BEGIN ")) || bytes.Contains(data, []byte("\n-----BEGIN ")) {
		return nil, errors.New("decode PEM document: expected one PEM block")
	}

	block, rest := pem.Decode(data)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("decode PEM document: invalid block or trailing data")
	}
	
	return block, nil
}
