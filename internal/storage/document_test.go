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

func TestDocumentWriteCreatesAndReplacesFile(t *testing.T) {
	home := setStorageTestHome(t)
	name := filepath.Join("config", "notes.txt")
	path := filepath.Join(home, "airlink", name)
	doc, err := OpenDocument(name, &testTextCodec{})
	require.NoError(t, err)

	for _, tt := range []struct {
		name string
		data string
	}{
		{name: "create in missing directory", data: "original contents"},
		{name: "replace with shorter contents", data: "new"},
		{name: "replace with empty contents", data: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, doc.Write(tt.data))

			onDisk, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tt.data, string(onDisk))
			readBack, err := doc.Read()
			require.NoError(t, err)
			require.Equal(t, tt.data, readBack)

			entries, err := os.ReadDir(filepath.Dir(path))
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, filepath.Base(path), entries[0].Name())
		})
	}
}

func TestDocumentWriteAbortsPartialEncoding(t *testing.T) {
	encodeErr := errors.New("partial encoding failed")
	for _, tt := range []struct {
		name      string
		hasTarget bool
	}{
		{name: "new document"},
		{name: "existing document", hasTarget: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := setStorageTestHome(t)
			name := filepath.Join("config", "notes.txt")
			path := filepath.Join(home, "airlink", name)
			if tt.hasTarget {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
				require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
			}

			doc, err := OpenDocument(name, &partialEncodeCodec{err: encodeErr})
			require.NoError(t, err)
			require.ErrorIs(t, doc.Write("partial"), encodeErr)

			if !tt.hasTarget {
				_, err := os.Stat(filepath.Join(home, "airlink"))
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, "original", string(got))
			entries, err := os.ReadDir(filepath.Dir(path))
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, filepath.Base(path), entries[0].Name())
		})
	}
}

func TestDocumentWriteLifecycle(t *testing.T) {
	setStorageTestHome(t)
	openErr := errors.New("open failed")
	encodeErr := errors.New("write failed")
	closeErr := errors.New("close failed")
	commitErr := errors.New("commit failed")
	abortErr := errors.New("abort failed")
	for _, tt := range []struct {
		name      string
		openErr   error
		writer    trackingWriter
		wantErr   error
		wantCalls []string
	}{
		{
			name:      "success",
			wantCalls: []string{"open", "encode", "close", "commit"},
		},
		{
			name:      "open failure",
			openErr:   openErr,
			wantErr:   openErr,
			wantCalls: []string{"open"},
		},
		{
			name:      "encode failure",
			writer:    trackingWriter{writeErr: encodeErr},
			wantErr:   encodeErr,
			wantCalls: []string{"open", "encode", "abort"},
		},
		{
			name:      "close failure",
			writer:    trackingWriter{closeErr: closeErr},
			wantErr:   closeErr,
			wantCalls: []string{"open", "encode", "close", "abort"},
		},
		{
			name:      "commit and abort failure",
			writer:    trackingWriter{commitErr: commitErr, abortErr: abortErr},
			wantErr:   commitErr,
			wantCalls: []string{"open", "encode", "close", "commit", "abort"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := OpenDocument("notes.txt", &testTextCodec{})
			require.NoError(t, err)
			writer := tt.writer
			doc.openWriter = func(path string) (file.Writer, error) {
				require.Equal(t, doc.path, path)
				writer.calls = append(writer.calls, "open")
				if tt.openErr != nil {
					return nil, tt.openErr
				}
				return &writer, nil
			}

			err = doc.Write("test data")
			require.ErrorIs(t, err, tt.wantErr)
			if writer.abortErr != nil {
				require.ErrorIs(t, err, writer.abortErr)
			}
			require.Equal(t, tt.wantCalls, writer.calls)
			if tt.openErr == nil {
				require.Equal(t, "test data", writer.data)
			}
			if tt.wantErr == nil || errors.Is(tt.wantErr, commitErr) {
				require.Equal(t, file.WriteCommitReplace, writer.commitMode)
			}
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

type partialEncodeCodec struct {
	testTextCodec
	err error
}

func (c *partialEncodeCodec) Encode(w io.Writer, data string) error {
	if err := c.testTextCodec.Encode(w, data); err != nil {
		return err
	}
	return c.err
}

type trackingWriter struct {
	calls      []string
	data       string
	commitMode file.WriterCommitMode
	writeErr   error
	closeErr   error
	commitErr  error
	abortErr   error
}

func (w *trackingWriter) Write(p []byte) (int, error) {
	w.calls = append(w.calls, "encode")
	w.data = string(p)
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	return len(p), nil
}

func (w *trackingWriter) Close() error {
	w.calls = append(w.calls, "close")
	return w.closeErr
}

func (w *trackingWriter) Commit(mode file.WriterCommitMode) error {
	w.calls = append(w.calls, "commit")
	w.commitMode = mode
	return w.commitErr
}

func (w *trackingWriter) Abort() error {
	w.calls = append(w.calls, "abort")
	return w.abortErr
}
