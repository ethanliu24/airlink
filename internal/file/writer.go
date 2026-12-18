package file

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type WriterCommitMode string

const (
	WriteCommitRaise   WriterCommitMode = "raise"
	WriteCommitReplace WriterCommitMode = "replace"
	WriteCommitAbort   WriterCommitMode = "abort"
)

var DuplicateFileFound = errors.New("duplicate file found")

type Writer interface {
	io.WriteCloser
	Commit(WriterCommitMode) error
	Abort() error
}

type FileWriter struct {
	destination string
	stagingPath string
	createdDirs []string
	stagingFile *os.File
	committed   bool
}

func (fw *FileWriter) Write(p []byte) (int, error) {
	if fw.stagingFile == nil {
		return 0, FileIsNullError
	}

	return fw.stagingFile.Write(p)
}

func (fw *FileWriter) Close() error {
	if fw.stagingFile == nil {
		return FileIsNullError
	}

	return fw.stagingFile.Close()
}

// Commit publishes the staged file. Raise mode preserves staging on a
// duplicate so the caller can retry. Other errors discard the staging file.
func (fw *FileWriter) Commit(m WriterCommitMode) (err error) {
	defer func() {
		if err != nil && !(m == WriteCommitRaise && errors.Is(err, DuplicateFileFound)) {
			err = errors.Join(err, fw.Abort())
		}
	}()

	mode, err := ParseWriteCommitMode(string(m))
	if err != nil {
		return err
	}

	err = os.Link(fw.stagingPath, fw.destination)
	if err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}

		switch mode {
		case WriteCommitRaise, WriteCommitAbort:
			return DuplicateFileFound
		case WriteCommitReplace:
			return os.Rename(fw.stagingPath, fw.destination)
		}
	}

	return os.Remove(fw.stagingPath)
}

func (fw *FileWriter) Abort() error {
	var abortErr error

	if fw.stagingFile != nil {
		if err := fw.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
			abortErr = errors.Join(abortErr, err)
		}
	}

	if fw.stagingPath != "" {
		if err := os.Remove(fw.stagingPath); err != nil &&
			!errors.Is(err, os.ErrNotExist) {
			abortErr = errors.Join(abortErr, err)
		}
	}

	removeCreatedDirs(fw.createdDirs)

	return abortErr
}

func generateStagingCanonicalPath(destination string) (string, error) {
	dir := filepath.Dir(destination)
	base := filepath.Base(destination)
	name := strings.TrimSuffix(base, filepath.Ext(base))

	randomBytes := make([]byte, 32)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", err
	}

	r := sha256.Sum256(randomBytes)
	hash := hex.EncodeToString(r[:])
	filename := fmt.Sprintf("%s-staging-%s.tmp", name, hash)
	canonicalPath := filepath.Join(dir, filename)

	return canonicalPath, nil
}

type OpenWriterFunc func(path string) (Writer, error)

func OpenWriter(path string) (Writer, error) {
	return openWriter(path, 0644, 0755)
}

// OpenStorageWriter requests 0600 for staging files and 0700 for new directories.
// Existing directories keep their permissions. On Windows, access depends on
// inherited ACLs, which Airlink does not verify.
//
// TODO: Before persisting identity keys on Windows, evaluate user-scoped DPAPI
// in the identity layer. These mode bits cannot enforce owner-only access there.
func OpenStorageWriter(path string) (Writer, error) {
	return openWriter(path, 0600, 0700)
}

func openWriter(path string, fileMode, dirMode os.FileMode) (Writer, error) {
	canonicalPath, err := resolveCanonicalPathForCreation(path)
	if err != nil {
		return nil, err
	}

	if canonicalPath == "" {
		return nil, fmt.Errorf("writer canonical path is empty")
	}

	err = validateRegularFileStr(canonicalPath)
	if err != nil {
		return nil, err
	}

	createdDirs, err := mkdirAllTracked(filepath.Dir(canonicalPath), dirMode)
	if err != nil {
		removeCreatedDirs(createdDirs)
		return nil, err
	}

	keepCreatedDirs := false
	defer func() {
		if !keepCreatedDirs {
			removeCreatedDirs(createdDirs)
		}
	}()

	stagingCanonicalPath, err := generateStagingCanonicalPath(canonicalPath)
	if err != nil {
		return nil, err
	}

	if stagingCanonicalPath == "" {
		return nil, fmt.Errorf("writer staging canonical path is empty")
	}

	stagingFile, err := os.OpenFile(
		stagingCanonicalPath,
		os.O_WRONLY|os.O_CREATE|os.O_EXCL,
		fileMode,
	)

	if err != nil {
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}

		existing, openErr := os.Open(stagingCanonicalPath)
		if openErr != nil {
			return nil, openErr
		}

		validateErr := validateRegularFile(existing)
		closeErr := existing.Close()

		if validateErr != nil {
			return nil, validateErr
		}

		if closeErr != nil {
			return nil, closeErr
		}

		return nil, DuplicateFileFound
	}

	keepCreatedDirs = true
	return &FileWriter{
		destination: canonicalPath,
		stagingPath: stagingCanonicalPath,
		createdDirs: createdDirs,
		stagingFile: stagingFile,
	}, nil
}

func ParseWriteCommitMode(mode string) (WriterCommitMode, error) {
	m := WriterCommitMode(mode)
	switch m {
	case WriteCommitRaise, WriteCommitReplace, WriteCommitAbort:
		return m, nil
	default:
		return "", fmt.Errorf("unrecognized writer commit mode: %s", mode)
	}
}
