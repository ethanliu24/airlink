package documents

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func testDocuments(t *testing.T) *Store {
	t.Helper()
	return testDocumentsIn(t, t.TempDir())
}

func testDocumentsIn(t *testing.T, dir string) *Store {
	t.Helper()
	docs, err := OpenDocumentsIn(dir, "file")
	require.NoError(t, err)
	return docs
}

func TestOpenDocumentsRejectsUnknownKeyStore(t *testing.T) {
	docs, err := OpenDocuments("unknown")
	require.ErrorContains(t, err, "AIRLINK_KEY_STORE")
	require.Nil(t, docs)
}

func TestOpenDocumentsWithoutConfigDir(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("AppData", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("home", "")

	docs, err := OpenDocuments("file")
	require.Error(t, err)
	require.Nil(t, docs)
}
