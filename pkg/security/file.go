// Package security holds the checks mdview applies to untrusted input:
// bounded, type-checked file reads and link validation.
package security

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// DefaultMaxFileSize is the largest document mdview opens (10 MiB).
const DefaultMaxFileSize int64 = 10 * 1024 * 1024

// binarySniffLen is how much of a file is checked for NUL bytes.
const binarySniffLen = 8192

// OpenDenied, if set, is asked to open a document that this process was
// denied permission to open. Under the sandbox the helper process opens
// some documents on behalf of the viewer (see sandbox.OpenDocument).
var OpenDenied func(absPath string) (*os.File, error)

// FileMeta holds metadata about a document read by SafeReadFile.
type FileMeta struct {
	Path      string
	BaseName  string
	SizeBytes int64
	LineCount int
	WordCount int
	ModTime   time.Time
}

// ValidateFilePath rejects empty paths and NUL bytes and returns the cleaned
// absolute path.
func ValidateFilePath(rawPath string) (string, error) {
	if rawPath == "" {
		return "", errors.New("file path is empty")
	}
	if strings.ContainsRune(rawPath, 0) {
		return "", errors.New("file path contains a NUL byte")
	}
	absPath, err := filepath.Abs(rawPath)
	if err != nil {
		return "", fmt.Errorf("cannot resolve path: %w", err)
	}
	return absPath, nil
}

func describeNonRegular(fi fs.FileInfo) error {
	mode := fi.Mode()
	switch {
	case fi.IsDir():
		return errors.New("the path is a directory, not a file")
	case mode&fs.ModeDevice != 0:
		return errors.New("refusing to open a device file")
	case mode&fs.ModeNamedPipe != 0:
		return errors.New("refusing to open a named pipe (FIFO)")
	case mode&fs.ModeSocket != 0:
		return errors.New("refusing to open a socket")
	}
	return fmt.Errorf("refusing to open a non-regular file (mode %v)", mode)
}

// SafeReadFile reads a document with bounded memory use.
//
// Only regular files are accepted. The type is checked with stat before
// opening (so device files and FIFOs are never opened) and again with fstat
// on the opened descriptor, which must refer to the same file; this closes
// the race between the check and the open. Files larger than maxBytes and
// binary files are rejected, and invalid UTF-8 is replaced with U+FFFD.
func SafeReadFile(path string, maxBytes int64) ([]byte, *FileMeta, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFileSize
	}
	absPath, err := ValidateFilePath(path)
	if err != nil {
		return nil, nil, err
	}
	before, err := os.Stat(absPath)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, describeNonRegular(before)
	}
	if before.Size() > maxBytes {
		return nil, nil, fmt.Errorf("file is too large (%d bytes, limit %d)", before.Size(), maxBytes)
	}

	f, err := os.OpenFile(absPath, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOCTTY, 0)
	if err != nil && OpenDenied != nil && errors.Is(err, fs.ErrPermission) {
		if alt, altErr := OpenDenied(absPath); altErr == nil {
			f, err = alt, nil
		}
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, describeNonRegular(fi)
	}
	if !os.SameFile(before, fi) {
		return nil, nil, errors.New("the file was replaced while it was being opened; try again")
	}

	content, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read failed: %w", err)
	}
	if int64(len(content)) > maxBytes {
		return nil, nil, fmt.Errorf("file grew beyond the limit of %d bytes while reading", maxBytes)
	}
	if bytes.IndexByte(content[:min(len(content), binarySniffLen)], 0) >= 0 {
		return nil, nil, errors.New("this looks like a binary file, not a text document")
	}
	if !utf8.Valid(content) {
		content = bytes.ToValidUTF8(content, []byte(string(utf8.RuneError)))
	}

	lines := bytes.Count(content, []byte{'\n'})
	if len(content) > 0 && content[len(content)-1] != '\n' {
		lines++
	}
	meta := &FileMeta{
		Path:      absPath,
		BaseName:  filepath.Base(absPath),
		SizeBytes: fi.Size(),
		LineCount: lines,
		WordCount: len(bytes.Fields(content)),
		ModTime:   fi.ModTime(),
	}
	return content, meta, nil
}

// IsPermissionError reports whether err was caused by missing permissions,
// which under the sandbox usually means the location is not readable.
func IsPermissionError(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}
