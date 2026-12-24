package officeart

import (
	"errors"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
)

// Expander reads the pictures of one file, each once however many shapes and
// store entries lead to it. Together the compressed metafiles may expand to
// what [limits.Expanded] allows for the data that holds them.
type Expander struct {
	lim  diag.Limits
	left int64
	seen map[seenBlip]expanded
}

type seenBlip struct {
	first          *byte
	size           int
	kind, instance uint16
}

type expanded struct {
	p   Picture
	ok  bool
	err error
}

// NewExpander returns a reader of the pictures of a file whose drawing data is
// size bytes long.
func NewExpander(lim diag.Limits, size int) *Expander {
	lim = lim.WithDefaults()
	return &Expander{lim: lim, left: limits.Expanded(lim, int64(size)), seen: map[seenBlip]expanded{}}
}

// Read is [ReadBlip] with MaxPartSize as the bound of one picture, and the
// bound on all of them. What it returns for the same record is the same data.
func (e *Expander) Read(r Record) (Picture, bool, error) {
	if len(r.Data) == 0 {
		return Picture{}, false, nil
	}
	key := seenBlip{&r.Data[0], len(r.Data), uint16(r.Type), uint16(r.Instance)}
	if got, ok := e.seen[key]; ok {
		return got.p, got.ok, got.err
	}
	var got expanded
	if size, deflated := deflatedSize(r); deflated && size <= e.lim.MaxPartSize {
		if size > e.left {
			got.err = e.over()
		} else if got.p, got.ok, got.err = ReadBlip(r, min(e.left, e.lim.MaxPartSize)); got.err != nil && e.left < e.lim.MaxPartSize {
			// The header understates what the data expands to.
			if isLimit(got.err) {
				got.err = e.over()
			}
		} else {
			e.left -= int64(len(got.p.Data))
		}
	} else {
		got.p, got.ok, got.err = ReadBlip(r, e.lim.MaxPartSize)
	}
	e.seen[key] = got
	return got.p, got.ok, got.err
}

func (e *Expander) over() error {
	return &diag.LimitError{Limit: "MaxExpansionRatio", Max: e.lim.MaxExpansionRatio}
}

func isLimit(err error) bool { return errors.Is(err, diag.ErrLimit) }

// deflatedSize is the size a metafile record says its compressed data has.
func deflatedSize(r Record) (int64, bool) {
	switch r.Type {
	case BlipEMF, BlipWMF, BlipPICT:
	default:
		return 0, false
	}
	skip := 16
	if r.Instance&1 != 0 {
		skip = 32
	}
	if len(r.Data) < skip+34 || r.Data[skip+32] != 0 {
		return 0, false
	}
	return int64(le.Uint32(r.Data[skip:])), true
}
