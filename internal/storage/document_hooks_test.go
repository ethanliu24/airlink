package storage

import (
	"errors"
	"os"
	"testing"

	"airlink/internal/file"

	"github.com/stretchr/testify/require"
)

func TestDocumentBeforeWriteHookRejectsWrite(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(testValuePtr("original")))
	rejected := errors.New("rejected")
	require.NoError(t, doc.BeforeWriteHook(func(*string) error {
		return rejected
	}))
	doc.openWriter = func(string) (file.Writer, error) {
		t.Fatal("writer opened after hook rejected write")
		return nil, nil
	}
	require.ErrorIs(t, doc.Write(testValuePtr("replacement")), rejected)
	data, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, "original", *data)
}

func TestDocumentBeforeWriteHookPreservesDefault(t *testing.T) {
	defaultValue := map[string]int{"count": 1}
	doc, err := OpenDocumentIn(t.TempDir(), "settings.json", testJSONCodec[map[string]int]{}, &defaultValue)
	require.NoError(t, err)
	require.NoError(t, doc.BeforeWriteHook(func(data *map[string]int) error {
		(*data)["count"]++
		return nil
	}))
	for range 2 {
		data, err := doc.Read()
		require.NoError(t, err)
		require.Equal(t, 2, (*data)["count"])
		require.Equal(t, 1, defaultValue["count"])
		require.NoError(t, os.Remove(doc.path))
	}
}

func TestDocumentWriteHooks(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)
	require.Error(t, doc.BeforeWriteHook(nil))
	require.Error(t, doc.AfterWriteHook(nil))

	var calls []string
	require.NoError(t, doc.BeforeWriteHook(func(data *string) error {
		calls = append(calls, "before")
		*data += "!"
		return nil
	}))
	require.NoError(t, doc.AfterWriteHook(func(data *string) error {
		calls = append(calls, "after")
		onDisk, err := os.ReadFile(doc.path)
		require.NoError(t, err)
		require.Equal(t, *data, string(onDisk))
		return nil
	}))

	require.NoError(t, doc.Create(testValuePtr("original")))
	require.Equal(t, []string{"before", "after"}, calls)
	require.ErrorIs(t, doc.Create(testValuePtr("duplicate")), os.ErrExist)
	require.Equal(t, []string{"before", "after", "before"}, calls)
}

func TestDocumentAfterWriteHookErrorKeepsCommittedData(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, testValuePtr("default"))
	require.NoError(t, err)
	hookErr := os.ErrExist
	require.NoError(t, doc.AfterWriteHook(func(*string) error {
		return hookErr
	}))

	_, err = doc.Read()
	var committed *AfterWriteHookError
	require.ErrorAs(t, err, &committed)
	require.ErrorIs(t, err, hookErr)
	require.Equal(t, doc.path, committed.Path)
	require.ErrorContains(t, err, "committed, but after write hook failed")
	data, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, "default", *data)

	err = doc.Update(func(data *string) error {
		*data += " updated"
		return nil
	})
	require.ErrorAs(t, err, &committed)
	data, err = doc.Read()
	require.NoError(t, err)
	require.Equal(t, "default updated", *data)
}

func TestDocumentWriteHookRegistrationReplacesCallbacks(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)

	oldHook := func(*string) error {
		t.Fatal("replaced hook was called")
		return nil
	}
	require.NoError(t, doc.BeforeWriteHook(oldHook))
	require.NoError(t, doc.AfterWriteHook(oldHook))

	var calls []string
	require.NoError(t, doc.BeforeWriteHook(func(*string) error {
		calls = append(calls, "before")
		return nil
	}))
	require.NoError(t, doc.AfterWriteHook(func(*string) error {
		calls = append(calls, "after")
		return nil
	}))
	require.Error(t, doc.BeforeWriteHook(nil))
	require.Error(t, doc.AfterWriteHook(nil))
	require.NoError(t, doc.Write(testValuePtr("saved")))
	require.Equal(t, []string{"before", "after"}, calls)
}

func TestDocumentAfterWriteHookSkipsFailedWrites(t *testing.T) {
	writeErr := errors.New("write failed")
	for _, tt := range []struct {
		name    string
		openErr error
		writer  trackingWriter
	}{
		{name: "open", openErr: writeErr},
		{name: "encode", writer: trackingWriter{writeErr: writeErr}},
		{name: "close", writer: trackingWriter{closeErr: writeErr}},
		{name: "commit", writer: trackingWriter{commitErr: writeErr}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, nil)
			require.NoError(t, err)
			doc.openWriter = func(string) (file.Writer, error) {
				if tt.openErr != nil {
					return nil, tt.openErr
				}
				return &tt.writer, nil
			}
			require.NoError(t, doc.AfterWriteHook(func(*string) error {
				t.Fatal("after hook called for failed write")
				return nil
			}))
			require.ErrorIs(t, doc.Write(testValuePtr("data")), writeErr)
		})
	}
}
