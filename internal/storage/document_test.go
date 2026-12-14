package storage

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"airlink/internal/file"

	"github.com/stretchr/testify/require"
)

func TestOpenDocumentOnFirstRun(t *testing.T) {
	home := setStorageTestHome(t)

	for _, name := range []string{
		"settings.json",
		"config/settings.json",
		"transfers/history.json",
		"notes.txt",
		"docs/notes.md",
		"certs/peer.pem",
		"nodeId",
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := OpenDocument(name, &testTextCodec{})
			require.NoError(t, err)
			require.Equal(t, filepath.Join(home, "airlink", name), doc.path)
		})
	}

	_, err := os.Stat(filepath.Join(home, "airlink"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestOpenDocumentWithExistingFile(t *testing.T) {
	home := setStorageTestHome(t)
	name := filepath.Join("config", "notes.txt")
	path := filepath.Join(home, "airlink", name)
	original := []byte("existing data")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, original, 0600))

	codec := &testTextCodec{}
	doc, err := OpenDocument(name, codec)
	require.NoError(t, err)
	require.Equal(t, path, doc.path)
	require.Same(t, codec, doc.codec)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, data)
}

func TestOpenDocumentRejectsInvalidNames(t *testing.T) {
	home := setStorageTestHome(t)
	tests := map[string]string{
		"empty":              "",
		"storage directory":  ".",
		"cleans to root":     "config/..",
		"parent traversal":   "../settings.json",
		"nested traversal":   "config/../../settings.json",
		"absolute file path": filepath.Join(home, "settings.json"),
	}
	for label, name := range tests {
		t.Run(label, func(t *testing.T) {
			doc, err := OpenDocument(name, &testTextCodec{})
			require.ErrorContains(t, err, "invalid storage document name")
			require.Nil(t, doc)
		})
	}
}

func TestDocumentReadLoadsCurrentFileContents(t *testing.T) {
	home := setStorageTestHome(t)
	name := filepath.Join("config", "notes.txt")
	path := filepath.Join(home, "airlink", name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	doc, err := OpenDocument(name, &testTextCodec{})
	require.NoError(t, err)

	for _, contents := range []string{"first read\n", "updated contents", ""} {
		require.NoError(t, os.WriteFile(path, []byte(contents), 0600))

		got, err := doc.Read()
		require.NoError(t, err)
		require.Equal(t, contents, got)
	}
}

func TestDocumentReadMissingFile(t *testing.T) {
	home := setStorageTestHome(t)
	doc, err := OpenDocument("notes.txt", &testTextCodec{})
	require.NoError(t, err)

	got, err := doc.Read()
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Empty(t, got)

	_, err = os.Stat(filepath.Join(home, "airlink"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestDocumentReadRejectsDirectory(t *testing.T) {
	home := setStorageTestHome(t)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "airlink", "notes.txt"), 0755))
	doc, err := OpenDocument("notes.txt", &testTextCodec{})
	require.NoError(t, err)

	got, err := doc.Read()
	require.ErrorContains(t, err, "path is not a regular file")
	require.Empty(t, got)
}

func TestDocumentReadClosesReader(t *testing.T) {
	home := setStorageTestHome(t)
	root := filepath.Join(home, "airlink")
	require.NoError(t, os.Mkdir(root, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes.txt"), []byte("test data"), 0600))

	decodeErr := errors.New("invalid document")
	for _, tt := range []struct {
		name    string
		codec   Codec[string]
		want    string
		wantErr error
	}{
		{name: "successful decode", codec: &testTextCodec{}, want: "test data"},
		{name: "failed decode", codec: &failingDecodeCodec{err: decodeErr}, wantErr: decodeErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := OpenDocument("notes.txt", tt.codec)
			require.NoError(t, err)
			var reader *closeTrackingReader
			doc.openReader = func(path string) (file.Reader, error) {
				opened, err := file.OpenReader(path)
				if err != nil {
					return nil, err
				}
				t.Cleanup(func() { _ = opened.Close() })
				reader = &closeTrackingReader{Reader: opened}
				return reader, nil
			}

			got, err := doc.Read()
			require.ErrorIs(t, err, tt.wantErr)
			require.Equal(t, tt.want, got)
			require.NotNil(t, reader)
			require.Equal(t, 1, reader.closeCalls)
		})
	}
}

func setStorageTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	switch runtime.GOOS {
	case "windows":
		t.Setenv("USERPROFILE", home)
	case "plan9":
		t.Setenv("home", home)
	default:
		t.Setenv("HOME", home)
	}
	return home
}

type testTextCodec struct{}

func (*testTextCodec) Encode(w io.Writer, data string) error {
	_, err := io.WriteString(w, data)
	return err
}

func (*testTextCodec) Decode(r io.Reader) (string, error) {
	data, err := io.ReadAll(r)
	return string(data), err
}

type failingDecodeCodec struct {
	testTextCodec
	err error
}

func (c *failingDecodeCodec) Decode(io.Reader) (string, error) {
	return "", c.err
}

type closeTrackingReader struct {
	file.Reader
	closeCalls int
}

func (r *closeTrackingReader) Close() error {
	r.closeCalls++
	return r.Reader.Close()
}
