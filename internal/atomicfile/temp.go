package atomicfile

import (
	"io/fs"
	"os"
	"sync"
)

// Temp is a file that is to be renamed over another. It is made beside its
// place at the first write, so that a process killed while the content is still
// being prepared leaves nothing behind. Remove may be called while another
// goroutine writes.
type Temp struct {
	dir, pattern string

	mu      sync.Mutex
	file    *os.File
	err     error // why the file could not be made
	removed bool
}

// NewTemp names, without making it, a file in dir after pattern, as
// [os.CreateTemp] does.
func NewTemp(dir, pattern string) *Temp { return &Temp{dir: dir, pattern: pattern} }

// File returns the file, making it if there is none yet.
func (t *Temp) File() (*os.File, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.removed:
		return nil, fs.ErrClosed
	case t.file == nil && t.err == nil:
		t.file, t.err = os.CreateTemp(t.dir, t.pattern)
	}
	return t.file, t.err
}

// Err returns why the file could not be made, or nil.
func (t *Temp) Err() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.err
}

// Write implements io.Writer.
func (t *Temp) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	f, err := t.File()
	if err != nil {
		return 0, err
	}
	return f.Write(p)
}

// Remove closes and deletes the file, if it was made and still has its name,
// and keeps it from being made later.
func (t *Temp) Remove() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.removed = true
	if t.file != nil {
		// Closed first: some systems do not delete an open file.
		t.file.Close()
		os.Remove(t.file.Name())
	}
}
