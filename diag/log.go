package diag

import (
	"slices"
	"sync"
)

// Log collects the defects found while reading one input. It is safe for use by
// several goroutines, and a nil *Log discards what it is given.
type Log struct {
	mu      sync.Mutex
	max     int
	list    []Defect
	dropped int
}

// NewLog returns a Log that keeps at most max defects; zero or negative means
// the default of [Limits.MaxDefects].
func NewLog(max int) *Log {
	return &Log{max: Limits{MaxDefects: max}.WithDefaults().MaxDefects}
}

// Add records a defect.
func (l *Log) Add(d Defect) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.max > 0 && len(l.list) >= l.max {
		l.dropped++
		return
	}
	l.list = append(l.list, d)
}

// Defects returns a copy of the defects kept, in the order they were found.
func (l *Log) Defects() []Defect {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.list)
}

// Omitted returns how many defects were not kept because the Log was full.
func (l *Log) Omitted() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.dropped
}
