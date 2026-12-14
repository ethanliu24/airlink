package storage

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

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
