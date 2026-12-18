package storage

import (
	"encoding/json"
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
	home := setStorageTestConfigDir(t)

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
			doc, err := OpenDocument(name, &testTextCodec{}, nil)
			require.NoError(t, err)
			require.Equal(t, filepath.Join(home, "airlink", name), doc.path)
		})
	}

	_, err := os.Stat(filepath.Join(home, "airlink"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestOpenDocumentWithExistingFile(t *testing.T) {
	home := setStorageTestConfigDir(t)
	name := filepath.Join("config", "notes.txt")
	path := filepath.Join(home, "airlink", name)
	original := []byte("existing data")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, original, 0600))

	codec := &testTextCodec{}
	doc, err := OpenDocument(name, codec, nil)
	require.NoError(t, err)
	require.Equal(t, path, doc.path)
	require.Same(t, codec, doc.codec)

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, original, data)
}

func TestOpenDocumentRejectsInvalidNames(t *testing.T) {
	home := setStorageTestConfigDir(t)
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
			doc, err := OpenDocument(name, &testTextCodec{}, nil)
			require.ErrorContains(t, err, "invalid storage document name")
			require.Nil(t, doc)
		})
	}
}

func TestOpenDocumentWithoutConfigDirectory(t *testing.T) {
	for _, name := range []string{"HOME", "AppData", "XDG_CONFIG_HOME", "home"} {
		t.Setenv(name, "")
	}
	if _, err := os.UserConfigDir(); err == nil {
		t.Skip("platform resolves a config directory without environment variables")
	}
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.ErrorContains(t, err, "resolve user config directory")
	require.Nil(t, doc)
}

func TestOpenDocumentInRejectsRelativeDirectory(t *testing.T) {
	doc, err := OpenDocumentIn("config", "notes.txt", &testTextCodec{}, nil)
	require.ErrorContains(t, err, "storage directory must be absolute")
	require.Nil(t, doc)
}

func TestDocumentExists(t *testing.T) {
	dir := t.TempDir()
	doc, err := OpenDocumentIn(dir, "nested/id", &testTextCodec{}, testValuePtr("default"))
	require.NoError(t, err)

	require.False(t, doc.Exists())
	require.NoDirExists(t, filepath.Join(dir, "nested"))

	require.NoError(t, doc.Write(testValuePtr("saved")))
	require.True(t, doc.Exists())

	require.NoError(t, os.Remove(doc.path))
	require.False(t, doc.Exists())

	require.NoError(t, os.Mkdir(doc.path, 0700))
	require.False(t, doc.Exists())
}

func TestDocumentExistsWithMalformedContents(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "id.json", &JSONCodec[string]{Version: 1}, nil)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(doc.path, []byte("{"), 0600))
	require.True(t, doc.Exists())
}

func TestDocumentReadLoadsCurrentFileContents(t *testing.T) {
	home := setStorageTestConfigDir(t)
	name := filepath.Join("config", "notes.txt")
	path := filepath.Join(home, "airlink", name)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	doc, err := OpenDocument(name, &testTextCodec{}, nil)
	require.NoError(t, err)

	for _, contents := range []string{"first read\n", "updated contents", ""} {
		require.NoError(t, os.WriteFile(path, []byte(contents), 0600))

		got, err := doc.Read()
		require.NoError(t, err)
		require.Equal(t, &contents, got)
	}
}

func TestDocumentReadMissingFile(t *testing.T) {
	home := setStorageTestConfigDir(t)
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)

	got, err := doc.Read()
	require.ErrorIs(t, err, os.ErrNotExist)
	require.Nil(t, got)

	_, err = os.Stat(filepath.Join(home, "airlink"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestDocumentReadPersistsAndRecreatesDefault(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := "default settings"
	doc, err := OpenDocument("config/settings.txt", &testTextCodec{}, &defaultValue)
	require.NoError(t, err)
	_, err = os.Stat(doc.path)
	require.ErrorIs(t, err, os.ErrNotExist)

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, &defaultValue, got)
	onDisk, err := os.ReadFile(doc.path)
	require.NoError(t, err)
	require.Equal(t, defaultValue, string(onDisk))

	require.NoError(t, doc.Write(testValuePtr("user settings")))
	got, err = doc.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr("user settings"), got)

	require.NoError(t, os.Remove(doc.path))
	got, err = doc.Read()
	require.NoError(t, err)
	require.Equal(t, &defaultValue, got)
	onDisk, err = os.ReadFile(doc.path)
	require.NoError(t, err)
	require.Equal(t, defaultValue, string(onDisk))
}

func TestDocumentReadPersistsZeroValueDefault(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := false
	doc, err := OpenDocument("enabled.json", testJSONCodec[bool]{}, &defaultValue)
	require.NoError(t, err)

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, &defaultValue, got)
	onDisk, err := os.ReadFile(doc.path)
	require.NoError(t, err)
	require.JSONEq(t, "false", string(onDisk))
}

func TestDocumentReadDoesNotInitializeOnDecodeError(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := "default"
	decodeErr := os.ErrNotExist
	doc, err := OpenDocument("notes.txt", &failingDecodeCodec{err: decodeErr}, &defaultValue)
	require.NoError(t, err)
	require.NoError(t, doc.Write(testValuePtr("original")))

	_, err = doc.Read()
	require.ErrorIs(t, err, decodeErr)
	onDisk, err := os.ReadFile(doc.path)
	require.NoError(t, err)
	require.Equal(t, "original", string(onDisk))
}

func TestDocumentReadReportsDefaultWriteFailure(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := "default"
	encodeErr := errors.New("cannot encode default")
	doc, err := OpenDocument("notes.txt", &partialEncodeCodec{err: encodeErr}, &defaultValue)
	require.NoError(t, err)

	got, err := doc.Read()
	require.ErrorIs(t, err, encodeErr)
	require.Nil(t, got)
	_, err = os.Stat(doc.path)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestDocumentDefaultCopyFailure(t *testing.T) {
	copyErr := errors.New("cannot copy default")
	for _, tt := range []struct {
		name  string
		codec Codec[string]
	}{
		{name: "encode", codec: &partialEncodeCodec{err: copyErr}},
		{name: "decode", codec: &failingDecodeCodec{err: copyErr}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", tt.codec, testValuePtr("default"))
			require.NoError(t, err)
			require.NoError(t, doc.BeforeWriteHook(func(*string) error {
				t.Fatal("before-write hook called after default copy failed")
				return nil
			}))
			doc.openWriter = func(string) (file.Writer, error) {
				t.Fatal("writer opened after default copy failed")
				return nil, nil
			}

			data, err := doc.Read()
			require.ErrorIs(t, err, copyErr)
			require.ErrorContains(t, err, "copy default")
			require.Nil(t, data)
			err = doc.Update(func(*string) error {
				t.Fatal("update callback called after default copy failed")
				return nil
			})
			require.ErrorIs(t, err, copyErr)
			require.ErrorContains(t, err, "copy default")
			require.NoFileExists(t, doc.path)
		})
	}
}

func TestDocumentReadKeepsFileCreatedByAnotherWriter(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := "default"
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, &defaultValue)
	require.NoError(t, err)
	other, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)
	doc.openWriter = func(path string) (file.Writer, error) {
		if err := other.Write(testValuePtr("created by another writer")); err != nil {
			return nil, err
		}
		return file.OpenWriter(path)
	}

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr("created by another writer"), got)
	entries, err := os.ReadDir(filepath.Dir(doc.path))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, filepath.Base(doc.path), entries[0].Name())
}

func TestDocumentReadRejectsDirectory(t *testing.T) {
	home := setStorageTestConfigDir(t)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "airlink", "notes.txt"), 0755))
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)

	got, err := doc.Read()
	require.ErrorContains(t, err, "path is not a regular file")
	require.Nil(t, got)
}

func TestDocumentReadClosesReader(t *testing.T) {
	home := setStorageTestConfigDir(t)
	root := filepath.Join(home, "airlink")
	require.NoError(t, os.MkdirAll(root, 0755))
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
			doc, err := OpenDocument("notes.txt", tt.codec, nil)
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
			if tt.wantErr != nil {
				require.Nil(t, got)
			} else {
				require.Equal(t, &tt.want, got)
			}
			require.NotNil(t, reader)
			require.Equal(t, 1, reader.closeCalls)
		})
	}
}

func TestDocumentReadAndUpdateRejectNilDecodedValue(t *testing.T) {
	setStorageTestConfigDir(t)
	doc, err := OpenDocument("notes.txt", &nilDecodeCodec{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(testValuePtr("original")))

	got, err := doc.Read()
	require.ErrorContains(t, err, "codec returned a nil value")
	require.Nil(t, got)

	callbackCalled := false
	writerOpened := false
	doc.openWriter = func(path string) (file.Writer, error) {
		writerOpened = true
		return file.OpenWriter(path)
	}
	err = doc.Update(func(*string) error {
		callbackCalled = true
		return nil
	})
	require.ErrorContains(t, err, "codec returned a nil value")
	require.False(t, callbackCalled)
	require.False(t, writerOpened)
	onDisk, err := os.ReadFile(doc.path)
	require.NoError(t, err)
	require.Equal(t, "original", string(onDisk))
}

func TestDocumentWriteRejectsNilBeforeOpeningWriter(t *testing.T) {
	setStorageTestConfigDir(t)
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(testValuePtr("original")))

	writerOpened := false
	doc.openWriter = func(path string) (file.Writer, error) {
		writerOpened = true
		return file.OpenWriter(path)
	}
	require.ErrorContains(t, doc.Write(nil), "nil value")
	require.False(t, writerOpened)

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr("original"), got)
}

func TestDocumentAcceptsPointerToNilSlice(t *testing.T) {
	setStorageTestConfigDir(t)
	doc, err := OpenDocument("history.json", testJSONCodec[[]string]{}, nil)
	require.NoError(t, err)

	var data []string
	require.NoError(t, doc.Write(&data))
	got, err := doc.Read()
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Nil(t, *got)
}

func TestDocumentDeleteIf(t *testing.T) {
	doc, err := OpenDocumentIn(t.TempDir(), "id", &testTextCodec{}, testValuePtr("default"))
	require.NoError(t, err)
	matches := func(value *string) bool { return *value == "first" }
	require.ErrorIs(t, doc.DeleteIf(matches), os.ErrNotExist)
	require.NoFileExists(t, doc.path)
	require.NoError(t, doc.Create(testValuePtr("second")))
	require.Error(t, doc.DeleteIf(matches))
	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, "second", *got)
	require.NoError(t, doc.Write(testValuePtr("first")))
	require.NoError(t, doc.DeleteIf(matches))
	require.NoFileExists(t, doc.path)
}

func TestDocumentCreateKeepsConcurrentWrite(t *testing.T) {
	dir := t.TempDir()
	first, err := OpenDocumentIn(dir, "id", &testTextCodec{}, nil)
	require.NoError(t, err)
	second, err := OpenDocumentIn(dir, "id", &testTextCodec{}, nil)
	require.NoError(t, err)
	second.openWriter = func(path string) (file.Writer, error) {
		require.NoError(t, first.Create(testValuePtr("first")))
		return file.OpenStorageWriter(path)
	}
	require.ErrorIs(t, second.Create(testValuePtr("second")), os.ErrExist)
	got, err := second.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr("first"), got)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestDocumentDuplicateCleanupFailure(t *testing.T) {
	abortErr := errors.New("cannot clean up staged file")
	for _, operation := range []string{"create", "read", "update"} {
		t.Run(operation, func(t *testing.T) {
			doc, err := OpenDocumentIn(t.TempDir(), "notes.txt", &testTextCodec{}, testValuePtr("default"))
			require.NoError(t, err)
			writer := &trackingWriter{commitErr: file.DuplicateFileFound, abortErr: abortErr}
			doc.openWriter = func(string) (file.Writer, error) {
				return writer, nil
			}
			updates := 0
			switch operation {
			case "create":
				err = doc.Create(testValuePtr("value"))
			case "read":
				var data *string
				data, err = doc.Read()
				require.Nil(t, data)
			case "update":
				err = doc.Update(func(*string) error {
					updates++
					return nil
				})
				require.Equal(t, 1, updates)
			}
			require.ErrorIs(t, err, os.ErrExist)
			require.ErrorIs(t, err, abortErr)
			require.Equal(t, []string{"encode", "close", "commit", "abort"}, writer.calls)
			require.Equal(t, file.WriteCommitRaise, writer.commitMode)
		})
	}
}

func TestDocumentWriteCreatesAndReplacesFile(t *testing.T) {
	home := setStorageTestConfigDir(t)
	name := filepath.Join("config", "notes.txt")
	path := filepath.Join(home, "airlink", name)
	doc, err := OpenDocument(name, &testTextCodec{}, nil)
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
			require.NoError(t, doc.Write(&tt.data))

			onDisk, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, tt.data, string(onDisk))
			readBack, err := doc.Read()
			require.NoError(t, err)
			require.Equal(t, &tt.data, readBack)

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
			home := setStorageTestConfigDir(t)
			name := filepath.Join("config", "notes.txt")
			path := filepath.Join(home, "airlink", name)
			if tt.hasTarget {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
				require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
			}

			doc, err := OpenDocument(name, &partialEncodeCodec{err: encodeErr}, nil)
			require.NoError(t, err)
			require.ErrorIs(t, doc.Write(testValuePtr("partial")), encodeErr)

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
	setStorageTestConfigDir(t)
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
			doc, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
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

			err = doc.Write(testValuePtr("test data"))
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

func TestDocumentUpdatePersistsChanges(t *testing.T) {
	setStorageTestConfigDir(t)
	type settings struct {
		DisplayName string
		AutoAccept  bool
	}
	doc, err := OpenDocument("settings.json", testJSONCodec[settings]{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(&settings{DisplayName: "before", AutoAccept: true}))

	require.NoError(t, doc.Update(func(data *settings) error {
		require.Equal(t, "before", data.DisplayName)
		data.DisplayName = "after"
		return nil
	}))

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, &settings{DisplayName: "after", AutoAccept: true}, got)
}

func TestDocumentUpdateAppendsToSlice(t *testing.T) {
	setStorageTestConfigDir(t)
	doc, err := OpenDocument("history.json", testJSONCodec[[]string]{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(&[]string{"first"}))

	require.NoError(t, doc.Update(func(history *[]string) error {
		*history = append(*history, "second")
		return nil
	}))

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, &[]string{"first", "second"}, got)
}

func TestDocumentUpdateSkipsCallbackWhenReadFails(t *testing.T) {
	setStorageTestConfigDir(t)
	decodeErr := errors.New("decode failed")
	for _, tt := range []struct {
		name         string
		codec        Codec[string]
		seedFile     bool
		defaultValue *string
		wantErr      error
	}{
		{name: "missing document", codec: &testTextCodec{}, wantErr: os.ErrNotExist},
		{name: "decode error", codec: &failingDecodeCodec{err: decodeErr}, seedFile: true, wantErr: decodeErr},
		{
			name: "decode error with default", codec: &failingDecodeCodec{err: os.ErrNotExist},
			seedFile: true, defaultValue: testValuePtr("default"), wantErr: os.ErrNotExist,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := OpenDocument(tt.name+".txt", tt.codec, tt.defaultValue)
			require.NoError(t, err)
			if tt.seedFile {
				require.NoError(t, doc.Write(testValuePtr("original")))
			}

			called := false
			err = doc.Update(func(*string) error {
				called = true
				return nil
			})
			require.ErrorIs(t, err, tt.wantErr)
			require.False(t, called)
			if tt.seedFile {
				data, err := os.ReadFile(doc.path)
				require.NoError(t, err)
				require.Equal(t, "original", string(data))
			} else {
				_, err := os.Stat(doc.path)
				require.ErrorIs(t, err, os.ErrNotExist)
			}
		})
	}
}

func TestDocumentUpdateCreatesMissingFileFromDefault(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := map[string]int{"seed": 1}
	doc, err := OpenDocument("settings.json", testJSONCodec[map[string]int]{}, &defaultValue)
	require.NoError(t, err)

	require.NoFileExists(t, doc.path)
	require.NoError(t, doc.Update(func(data *map[string]int) error {
		require.Equal(t, map[string]int{"seed": 1}, *data)
		require.NoFileExists(t, doc.path)
		(*data)["seed"]++
		(*data)["added"] = 3
		return nil
	}))

	require.FileExists(t, doc.path)
	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, map[string]int{"seed": 2, "added": 3}, *got)
	require.Equal(t, map[string]int{"seed": 1}, defaultValue)
}

func TestDocumentUpdateDoesNotCreateFileWhenCallbackFails(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := map[string]int{"seed": 1}
	doc, err := OpenDocument("settings.json", testJSONCodec[map[string]int]{}, &defaultValue)
	require.NoError(t, err)

	callbackErr := errors.New("edit rejected")
	err = doc.Update(func(data *map[string]int) error {
		(*data)["seed"]++
		return callbackErr
	})
	require.ErrorIs(t, err, callbackErr)
	require.NoFileExists(t, doc.path)
	require.Equal(t, map[string]int{"seed": 1}, defaultValue)
}

func TestDocumentUpdateRetriesWhenAnotherWriterCreatesFile(t *testing.T) {
	setStorageTestConfigDir(t)
	defaultValue := "default"
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, &defaultValue)
	require.NoError(t, err)
	other, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)

	var inputs []string
	require.NoError(t, doc.Update(func(data *string) error {
		inputs = append(inputs, *data)
		if len(inputs) == 1 {
			require.NoError(t, other.Create(testValuePtr("created by another writer")))
		}
		*data += " plus my change"
		return nil
	}))
	require.Equal(t, []string{"default", "created by another writer"}, inputs)

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr("created by another writer plus my change"), got)
	entries, err := os.ReadDir(filepath.Dir(doc.path))
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestDocumentUpdateSkipsWriteWhenCallbackFails(t *testing.T) {
	setStorageTestConfigDir(t)
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(testValuePtr("original")))

	openedWriter := false
	doc.openWriter = func(path string) (file.Writer, error) {
		openedWriter = true
		return file.OpenWriter(path)
	}
	callbackErr := errors.New("edit rejected")
	err = doc.Update(func(data *string) error {
		*data = "discarded change"
		return callbackErr
	})
	require.ErrorIs(t, err, callbackErr)
	require.False(t, openedWriter)

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr("original"), got)
}

func TestDocumentUpdateReturnsWriteError(t *testing.T) {
	setStorageTestConfigDir(t)
	doc, err := OpenDocument("notes.txt", &testTextCodec{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(testValuePtr("original")))

	writeErr := errors.New("could not open writer")
	doc.openWriter = func(string) (file.Writer, error) {
		return nil, writeErr
	}
	err = doc.Update(func(data *string) error {
		*data = "unsaved"
		return nil
	})
	require.ErrorIs(t, err, writeErr)
	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr("original"), got)
}

func TestDocumentUpdateSerializesConcurrentIncrements(t *testing.T) {
	setStorageTestConfigDir(t)
	doc, err := OpenDocument("counter.json", testJSONCodec[int]{}, testValuePtr(0))
	require.NoError(t, err)

	const workers = 16
	start := make(chan struct{})
	results := make(chan error, workers)
	for range workers {
		go func() {
			<-start
			results <- doc.Update(func(count *int) error {
				*count += 1
				return nil
			})
		}()
	}
	close(start)
	for range workers {
		require.NoError(t, <-results)
	}

	got, err := doc.Read()
	require.NoError(t, err)
	require.Equal(t, testValuePtr(workers), got)
}

func setStorageTestConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("home", dir)
	configDir, err := os.UserConfigDir()
	require.NoError(t, err)
	return configDir
}

func testValuePtr[T any](value T) *T {
	return &value
}

type testJSONCodec[T any] struct{}

func (testJSONCodec[T]) Encode(w io.Writer, data *T) error {
	return json.NewEncoder(w).Encode(data)
}

func (testJSONCodec[T]) Decode(r io.Reader) (*T, error) {
	var data T
	if err := json.NewDecoder(r).Decode(&data); err != nil {
		return nil, err
	}
	return &data, nil
}

type testTextCodec struct{}

func (*testTextCodec) Encode(w io.Writer, data *string) error {
	_, err := io.WriteString(w, *data)
	return err
}

func (*testTextCodec) Decode(r io.Reader) (*string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return testValuePtr(string(data)), nil
}

type failingDecodeCodec struct {
	testTextCodec
	err error
}

func (c *failingDecodeCodec) Decode(io.Reader) (*string, error) {
	return nil, c.err
}

type nilDecodeCodec struct{ testTextCodec }

func (*nilDecodeCodec) Decode(io.Reader) (*string, error) {
	return nil, nil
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

func (c *partialEncodeCodec) Encode(w io.Writer, data *string) error {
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

func TestOpenDocumentIn(t *testing.T) {
	dir := t.TempDir()
	doc, err := OpenDocumentIn(dir, "nested/settings", &testTextCodec{}, nil)
	require.NoError(t, err)
	require.NoError(t, doc.Write(testValuePtr("first")))
	require.NoError(t, doc.Write(testValuePtr("replacement")))
	path := filepath.Join(dir, "nested", "settings")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "replacement", string(data))

	if runtime.GOOS != "windows" {
		for _, name := range []string{path, filepath.Dir(path)} {
			info, err := os.Stat(name)
			require.NoError(t, err)
			require.Zero(t, info.Mode().Perm()&0077)
		}
	}
}
