package storage

import (
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestPEMCodecDocument(t *testing.T) {
	dir := t.TempDir()
	doc, err := OpenDocumentIn(dir, "key.pem", PEMCodec{}, nil)
	require.NoError(t, err)

	block := &pem.Block{
		Type:    "PRIVATE KEY",
		Headers: map[string]string{"Comment": "example"},
		Bytes:   []byte{0, 1, 2, 255},
	}
	require.NoError(t, doc.Write(block))
	data, err := os.ReadFile(filepath.Join(dir, "key.pem"))
	require.NoError(t, err)
	require.Equal(t, pem.EncodeToMemory(block), data)

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, block, got)
}

func TestPEMCodecRejectsInvalidDocuments(t *testing.T) {
	const valid = "-----BEGIN TEST-----\nAQID\n-----END TEST-----\n"
	codec := PEMCodec{}
	for name, input := range map[string]string{
		"empty":                 "",
		"invalid base64":        strings.Replace(valid, "AQID", "!!!!", 1),
		"leading data":          "unexpected\n" + valid,
		"trailing data":         valid + "unexpected",
		"multiple blocks":       valid + valid,
		"malformed first block": "-----BEGIN TEST-----\n" + valid,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := codec.Decode(strings.NewReader(input))
			require.Error(t, err)
		})
	}
}

func TestPEMCodecErrors(t *testing.T) {
	codec := PEMCodec{}
	require.Error(t, codec.Encode(io.Discard, nil))
	require.Error(t, codec.Encode(io.Discard, &pem.Block{Type: "TEST", Headers: map[string]string{"bad:key": "value"}}))

	block := &pem.Block{Type: "TEST", Bytes: []byte("data")}
	short := jsonTestWriter(func([]byte) (int, error) { return 1, nil })
	require.ErrorIs(t, codec.Encode(short, block), io.ErrShortWrite)
	_, err := codec.Decode(iotest.ErrReader(io.ErrUnexpectedEOF))
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}
