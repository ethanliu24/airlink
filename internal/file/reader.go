package file

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/djherbis/times"
)

const BYTES_TO_READ int = 1024 * 4

type Reader interface {
	io.ReadCloser
	Stat() (os.FileInfo, error)
	// CreationTime returns the file's creation time, or zero when unavailable.
	CreationTime() time.Time
	Seek(int64, int) (int64, error)
}

type FileReader struct {
	file *os.File
}

func (fr *FileReader) Read(p []byte) (int, error) {
	if fr.file == nil {
		return 0, FileIsNullError
	}

	return fr.file.Read(p)
}

func (fr *FileReader) Close() error {
	if fr.file == nil {
		return FileIsNullError
	}

	return fr.file.Close()
}

func (fr *FileReader) Stat() (os.FileInfo, error) {
	return fr.file.Stat()
}

func (fr *FileReader) CreationTime() time.Time {
	if fr.file == nil {
		return time.Time{}
	}

	timestamps, err := times.StatFile(fr.file)
	if err != nil || !timestamps.HasBirthTime() {
		return time.Time{}
	}

	return timestamps.BirthTime()
}

func (fr *FileReader) Seek(offset int64, whence int) (int64, error) {
	if fr.file == nil {
		return 0, FileIsNullError
	}

	return fr.file.Seek(offset, whence)
}

type OpenReaderFunc func(path string) (Reader, error)

func OpenReader(path string) (Reader, error) {
	canonicalPath, err := resolveCanonicalPath(path)
	if err != nil {
		return nil, err
	}

	info, err := os.Stat(*canonicalPath)
	if err != nil {
		return nil, fmt.Errorf("stat source file: %w", err)
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("path is not a regular file: %s", *canonicalPath)
	}

	file, err := os.Open(*canonicalPath)
	if err != nil {
		return nil, err
	}

	err = validateRegularFile(file)
	if err != nil {
		return nil, err
	}

	return &FileReader{
		file: file,
	}, nil
}
