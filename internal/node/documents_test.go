package node

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func testDocuments(t *testing.T) *documents {
	t.Helper()
	return testDocumentsIn(t, t.TempDir())
}

func testDocumentsIn(t *testing.T, dir string) *documents {
	t.Helper()
	docs, err := openDocumentsIn(dir, "file")
	require.NoError(t, err)
	return docs
}

func TestOpenDocumentsRejectsUnknownKeyStore(t *testing.T) {
	docs, err := openDocuments("unknown")
	require.ErrorContains(t, err, "AIRLINK_KEY_STORE")
	require.Nil(t, docs)
}
