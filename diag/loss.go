package diag

import (
	"slices"
	"sync"
)

// LossKind says what a conversion did with something it could not carry over.
type LossKind uint8

const (
	// Omitted means the content or property is not in the result.
	Omitted LossKind = iota + 1
	// Approximated means the result holds something close to the original.
	Approximated
)

// String returns "omitted" or "approximated".
func (k LossKind) String() string {
	switch k {
	case Omitted:
		return "omitted"
	case Approximated:
		return "approximated"
	}
	return "unknown"
}

// MaxLossLocations is how many places a [Loss] records; further occurrences
// are only counted.
const MaxLossLocations = 16

// Loss is one kind of thing that a conversion dropped or approximated.
type Loss struct {
	// Code is a stable, lower-case, dot-separated identifier such as
	// "rtf.smartart". The first segment names the target or source format. A
	// code is never reused for another meaning.
	Code string
	Kind LossKind
	// Message is an English sentence for people; do not parse it.
	Message string
	// Count is how often it happened.
	Count int
	// Locations are the first [MaxLossLocations] places it happened, where
	// they are known.
	Locations []Location
}

// LossReport collects what a format conversion lost. Every conversion returns
// one. The zero value is an empty report ready for use, a nil *LossReport
// discards what it is given, and it is safe for use by several goroutines.
type LossReport struct {
	mu    sync.Mutex
	list  []Loss
	index map[lossKey]int
}

type lossKey struct {
	code string
	kind LossKind
}

// Add records one occurrence. Occurrences with the same code and kind are
// counted together under the message of the first. A zero location is not
// recorded.
func (r *LossReport) Add(code string, kind LossKind, loc Location, message string) {
	l := Loss{Code: code, Kind: kind, Message: message, Count: 1}
	if loc != (Location{}) {
		l.Locations = []Location{loc}
	}
	r.add(l)
}

func (r *LossReport) add(l Loss) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := lossKey{l.Code, l.Kind}
	i, ok := r.index[k]
	if !ok {
		if r.index == nil {
			r.index = map[lossKey]int{}
		}
		i = len(r.list)
		r.index[k] = i
		r.list = append(r.list, Loss{Code: l.Code, Kind: l.Kind, Message: l.Message})
	}
	e := &r.list[i]
	e.Count += l.Count
	n := min(len(l.Locations), MaxLossLocations-len(e.Locations))
	e.Locations = append(e.Locations, l.Locations[:n]...)
}

// Merge adds everything in other, as a conversion made of several steps does.
func (r *LossReport) Merge(other *LossReport) {
	for _, l := range other.Losses() {
		r.add(l)
	}
}

// Losses returns a copy of the entries in the order they were first recorded.
func (r *LossReport) Losses() []Loss {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := slices.Clone(r.list)
	for i := range out {
		out[i].Locations = slices.Clone(out[i].Locations)
	}
	return out
}

// Lossless reports whether nothing was recorded.
func (r *LossReport) Lossless() bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.list) == 0
}
