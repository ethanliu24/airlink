package file

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	require.NoError(t, os.WriteFile(path, nil, 0600))

	require.NoError(t, CheckPath(dir))
	require.Error(t, CheckPath(path))
	require.Error(t, CheckPath(filepath.Join(dir, "missing")))
	require.Error(t, CheckPath("."))
}

func TestCheckFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")

	exists, err := CheckFile(path)
	require.NoError(t, err)
	require.False(t, exists)

	require.NoError(t, os.WriteFile(path, nil, 0600))
	exists, err = CheckFile(path)
	require.NoError(t, err)
	require.True(t, exists)

	exists, err = CheckFile(dir)
	require.Error(t, err)
	require.False(t, exists)

	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(dir, "link.txt")
		if err := os.Symlink(path, link); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		exists, err := CheckFile(link)
		require.Error(t, err)
		require.False(t, exists)
	})
}

func TestResolveCanonicalPath(t *testing.T) {
	t.Run("resolves path", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "test.txt")
		require.NoError(t, os.WriteFile(path, []byte("test"), 0644))

		got, err := resolveCanonicalPath(path)

		require.NoError(t, err)
		require.NotNil(t, got)

		expected, err := filepath.EvalSymlinks(path)
		require.NoError(t, err)

		assert.Equal(t, expected, *got)
	})

	t.Run("resolves symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(dir, "target.txt")
		link := filepath.Join(dir, "link.txt")

		require.NoError(t, os.WriteFile(target, []byte("test"), 0644))
		require.NoError(t, os.Symlink(target, link))

		got, err := resolveCanonicalPath(link)
		require.NoError(t, err)
		require.NotNil(t, got)

		expected, err := filepath.EvalSymlinks(target)
		require.NoError(t, err)

		assert.Equal(t, expected, *got)
	})

	t.Run("returns error for nonexistent path", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.txt")

		got, err := resolveCanonicalPath(path)

		assert.Nil(t, got)
		assert.Error(t, err)
	})
}
