package zipio

import (
	"io"

	"recursiveai.org/go/onearchive/flate"

	"recursiveai.org/go/onedocument/diag"
)

// Clean copies the entries that keep accepts into a new archive that holds
// nothing but their names and content: no archive or entry comments, no extra
// fields and no bytes between records. Entries are not recompressed.
func Clean(dst io.Writer, src io.ReaderAt, size int64, lim diag.Limits, keep func(name string) bool) error {
	r, err := NewReader(src, size, lim)
	if err != nil {
		return err
	}
	w := NewWriter(dst)
	for _, e := range r.Entries() {
		if !keep(e.Name) {
			continue
		}
		stored, err := e.OpenRaw()
		if err != nil {
			return err
		}
		h := e.Header
		h.Comment, h.Extra = "", nil
		h.Flags &^= flagDescriptor
		if err := w.raw(h, stored); err != nil {
			return err
		}
	}
	return w.Close()
}

// InflatePrefix expands raw Deflate data found outside an archive's directory,
// stopping after max bytes. It returns what could be read, so data that is
// cut short or followed by other bytes is still seen.
func InflatePrefix(data []byte, max int64) []byte {
	zr := flate.NewReader(&sliceReader{data}, flate.WithTrailingData(),
		flate.WithLimits(flate.Limits{MaxTotalSize: flate.Unlimited, MaxExpansionRatio: flate.Unlimited}))
	out, _ := io.ReadAll(io.LimitReader(zr, max))
	return out
}

type sliceReader struct{ b []byte }

func (s *sliceReader) Read(p []byte) (int, error) {
	if len(s.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, s.b)
	s.b = s.b[n:]
	return n, nil
}
