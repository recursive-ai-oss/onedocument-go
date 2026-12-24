// Package atomicfile replaces files completely or not at all, and reads files
// that such a replacement may overwrite.
package atomicfile

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Source is an open file that can let go of the file system: after Detach it
// reads from memory, so the file can be replaced, which some systems refuse for
// an open one. It is safe for concurrent use.
type Source struct {
	mu   sync.RWMutex
	r    io.ReaderAt
	file *os.File
	size int64
}

// Open opens a file for reading.
func Open(path string) (*Source, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &Source{r: f, file: f, size: st.Size()}, nil
}

// Size returns the length of the file when it was opened.
func (s *Source) Size() int64 { return s.size }

// ReadAt implements io.ReaderAt.
func (s *Source) ReadAt(p []byte, off int64) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.r.ReadAt(p, off)
}

// Close releases the file. It may be called more than once, and on nil.
func (s *Source) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	f := s.file
	s.file = nil
	return f.Close()
}

// Same reports whether path names the file the source still has open.
func (s *Source) Same(path string) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.file == nil {
		return false
	}
	own, err1 := s.file.Stat()
	other, err2 := os.Stat(path)
	return err1 == nil && err2 == nil && os.SameFile(own, other)
}

func (s *Source) detach() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := make([]byte, s.size)
	if n, err := s.file.ReadAt(data, 0); n < len(data) {
		return err
	}
	s.r = bytes.NewReader(data)
	f := s.file
	s.file = nil
	return f.Close()
}

type writer struct {
	ctx context.Context
	w   io.Writer
}

func (w writer) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.w.Write(p)
}

// Writer returns w failing with the error of ctx once ctx is done.
func Writer(ctx context.Context, w io.Writer) io.Writer { return writer{ctx, w} }

// Write gives path the content that write produces. It goes to a temporary
// file beside path, which is then renamed over it, so that a failure, or ctx
// ending, leaves an existing file as it was. An existing file keeps its
// permissions. from, which may be nil, is detached first if path is its file.
func Write(ctx context.Context, path string, from *Source, write func(io.Writer) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	pending := NewTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	done := false
	defer func() {
		// Also when write panics.
		if !done {
			pending.Remove()
		}
	}()
	if err = write(Writer(ctx, pending)); err != nil {
		if failed := pending.Err(); failed != nil {
			return failed
		}
		return err
	}
	tmp, err := pending.File()
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if st, e := os.Stat(path); e == nil {
		mode = st.Mode().Perm()
	}
	if err = tmp.Chmod(mode); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if from.Same(path) {
		if err = from.detach(); err != nil {
			return err
		}
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	done = true
	return nil
}
