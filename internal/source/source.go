// Package source takes in the files that readers of whole formats are given.
package source

import (
	"io"
	"math"
	"os"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
)

// ReadAll returns the size bytes of r, refusing more than max before
// allocating.
func ReadAll(r io.ReaderAt, size, max int64) ([]byte, error) {
	if size < 0 {
		return nil, diag.NewError(diag.ErrInvalid, "input.size", diag.Location{}, "the size is negative")
	}
	if size > max {
		return nil, limits.Exceeded("MaxPartSize", max, diag.Location{})
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(io.NewSectionReader(r, 0, size), b); err != nil {
		return nil, err
	}
	return b, nil
}

// Open opens a file and returns its size with it.
func Open(path string) (*os.File, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

// File returns the content of the file at path, refusing more than max bytes.
// It reads pipes and other files whose size is not known.
func File(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, min(max, math.MaxInt64-1)+1))
	if err == nil && int64(len(b)) > max {
		err = limits.Exceeded("MaxPartSize", max, diag.Location{})
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}
