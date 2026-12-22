// Package limits applies the resource limits of package diag.
package limits

import (
	"io"
	"slices"

	"recursiveai.org/go/onedocument/diag"
)

// Exceeded returns the error for the limit with the given field name.
func Exceeded(name string, max int64, loc diag.Location) error {
	return &diag.LimitError{Limit: name, Max: max, Location: loc}
}

// ReadAll is io.ReadAll bounded by MaxPartSize: the input is never buffered
// beyond the limit.
func ReadAll(r io.Reader, lim diag.Limits, loc diag.Location) ([]byte, error) {
	max := lim.WithDefaults().MaxPartSize
	buf := make([]byte, 0, 4096)
	for {
		if len(buf) == cap(buf) {
			buf = slices.Grow(buf, len(buf))
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > max {
			return nil, Exceeded("MaxPartSize", max, loc)
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}
