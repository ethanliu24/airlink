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

func TestDocumentCreateHooks(t *testing.T) {
	for _, operation := range []string{"create", "read default", "update default", "write"} {
		t.Run(operation, func(t *testing.T) {
			defaultValue := "default"
			doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, &defaultValue)
			require.NoError(t, err)
			var calls []string
			require.NoError(t, doc.BeforeWriteHook(func(*string) error {
				calls = append(calls, "before write")
				return nil
			}))
			require.NoError(t, doc.BeforeCreateHook(func(data *string) error {
				calls = append(calls, "before create")
				*data += " created"
				return nil
			}))
			require.NoError(t, doc.AfterCreateHook(func(data *string) error {
				calls = append(calls, "after create")
				onDisk, err := os.ReadFile(doc.path)
				require.NoError(t, err)
				require.Equal(t, *data, string(onDisk))
				return nil
			}))
			require.NoError(t, doc.AfterWriteHook(func(*string) error {
				calls = append(calls, "after write")
				return nil
			}))

			want := "default created"
			switch operation {
			case "create":
				require.NoError(t, doc.Create(testValuePtr("default")))
			case "read default":
				_, err := doc.Read()
				require.NoError(t, err)
			case "update default":
				require.NoError(t, doc.Update(func(data *string) error {
					*data += " updated"
					return nil
				}))
				want = "default updated created"
			case "write":
				require.NoError(t, doc.Write(testValuePtr("default")))
				want = "default"
			}
			if operation == "write" {
				require.Equal(t, []string{"before write", "after write"}, calls)
			} else {
				require.Equal(t, []string{"before write", "before create", "after create", "after write"}, calls)
			}
			data, err := doc.Read()
			require.NoError(t, err)
			require.Equal(t, want, *data)
			require.Equal(t, "default", defaultValue)

			calls = nil
			require.ErrorIs(t, doc.Create(testValuePtr("duplicate")), os.ErrExist)
			require.Equal(t, []string{"before write", "before create"}, calls)
			calls = nil
			require.NoError(t, doc.Update(func(*string) error { return nil }))
			require.Equal(t, []string{"before write", "after write"}, calls)
		})
	}
}

func TestDocumentCreateHookFailures(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)
	require.Error(t, doc.BeforeCreateHook(nil))
	require.Error(t, doc.AfterCreateHook(nil))
	hookErr := errors.New("create hook rejected")
	require.NoError(t, doc.BeforeCreateHook(func(*string) error { return hookErr }))
	require.ErrorIs(t, doc.Create(testValuePtr("rejected")), hookErr)
	require.NoFileExists(t, doc.path)

	require.NoError(t, doc.BeforeCreateHook(func(*string) error { return nil }))
	require.NoError(t, doc.AfterCreateHook(func(*string) error { return hookErr }))
	require.NoError(t, doc.AfterWriteHook(func(*string) error {
		t.Fatal("after-write hook called after after-create hook failed")
		return nil
	}))
	err = doc.Create(testValuePtr("committed"))
	var committed *AfterCreateHookError
	require.ErrorAs(t, err, &committed)
	require.ErrorIs(t, err, hookErr)
	require.ErrorContains(t, err, "committed, but after create hook failed")
	require.Equal(t, doc.path, committed.Path)
	data, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, "committed", *data)
}

func TestDocumentCreateHookPreservesDefault(t *testing.T) {
	defaultValue := map[string]int{"count": 1}
	doc, err := OpenDocumentIn(t.TempDir(), "settings.json", testJSONCodec[map[string]int]{}, &defaultValue)
	require.NoError(t, err)
	require.NoError(t, doc.BeforeCreateHook(func(data *map[string]int) error {
		(*data)["count"]++
		return nil
	}))
	require.NoError(t, doc.AfterCreateHook(func(data *map[string]int) error {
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

func TestDocumentValidateHook(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "number.json", testJSONCodec[int]{}, nil)
	require.NoError(t, err)
	require.Error(t, doc.ValidateHook(nil))

	validationErr := errors.New("number must be greater than five")
	require.NoError(t, doc.ValidateHook(func(data *int) error {
		if *data <= 5 {
			return validationErr
		}
		return nil
	}))

	require.ErrorIs(t, doc.Create(testValuePtr(5)), validationErr)
	require.NoFileExists(t, doc.path)
	require.NoError(t, doc.Create(testValuePtr(6)))
	require.ErrorIs(t, doc.Write(testValuePtr(4)), validationErr)
	require.ErrorIs(t, doc.Update(func(data *int) error {
		*data = 5
		return nil
	}), validationErr)

	data, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, 6, *data)

	require.NoError(t, os.WriteFile(doc.path, []byte("4"), 0600))
	data, err = doc.Read()
	require.ErrorIs(t, err, validationErr)
	require.Nil(t, data)
	require.ErrorIs(t, doc.Update(func(*int) error {
		t.Fatal("update callback called with invalid stored data")
		return nil
	}), validationErr)
	onDisk, err := os.ReadFile(doc.path)
	require.NoError(t, err)
	require.Equal(t, "4", string(onDisk))
}

func TestDocumentValidateHookRunsAfterBeforeHooks(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "number.json", testJSONCodec[int]{}, testValuePtr(1))
	require.NoError(t, err)
	var calls []string
	require.NoError(t, doc.ValidateHook(func(data *int) error {
		calls = append(calls, "validate")
		require.Equal(t, 7, *data)
		return nil
	}))
	require.NoError(t, doc.BeforeWriteHook(func(data *int) error {
		calls = append(calls, "before write")
		*data += 2
		return nil
	}))
	require.NoError(t, doc.BeforeCreateHook(func(data *int) error {
		calls = append(calls, "before create")
		*data += 3
		return nil
	}))
	require.NoError(t, doc.AfterCreateHook(func(*int) error {
		calls = append(calls, "after create")
		return nil
	}))
	require.NoError(t, doc.Update(func(data *int) error {
		*data++
		return nil
	}))
	require.Equal(t, []string{"before write", "before create", "validate", "after create"}, calls)
	require.Equal(t, 1, *doc.DefaultValue)

	data, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, 7, *data)
	require.Equal(t, []string{"before write", "before create", "validate", "after create", "validate"}, calls)
}

func TestDocumentValidateHookRejectsInvalidDefault(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "number.json", testJSONCodec[int]{}, testValuePtr(5))
	require.NoError(t, err)
	validationErr := errors.New("number must be greater than five")
	require.NoError(t, doc.ValidateHook(func(data *int) error {
		if *data <= 5 {
			return validationErr
		}
		return nil
	}))

	data, err := doc.Read()
	require.ErrorIs(t, err, validationErr)
	require.Nil(t, data)
	require.NoFileExists(t, doc.path)

	require.NoError(t, doc.Update(func(data *int) error {
		*data = 6
		return nil
	}))
	data, err = doc.Read()
	require.NoError(t, err)
	require.Equal(t, 6, *data)
	require.Equal(t, 5, *doc.DefaultValue)
}
