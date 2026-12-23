package stop

import (
	"context"
	"errors"
	"sync/atomic"
)

// Counter is a context that is cancelled at a chosen look at it, and counts
// the looks. Tests use it to cancel in the middle of work without timing.
type Counter struct {
	context.Context
	// After is the number of looks that find the context alive; a negative
	// one never cancels.
	After int64
	looks atomic.Int64
}

// NewCounter returns a Counter that cancels after the given number of looks.
func NewCounter(after int64) *Counter { return &Counter{Context: context.Background(), After: after} }

// Looks returns how often Err was called.
func (c *Counter) Looks() int64 { return c.looks.Load() }

// Err implements [context.Context].
func (c *Counter) Err() error {
	if n := c.looks.Add(1); c.After >= 0 && n > c.After {
		return context.Canceled
	}
	return nil
}

// Verify runs an operation on a small and a large input and reports how it
// fails to stop: the looks at the context must grow with the input, and a
// context cancelled at the first, a middle or the last look must end the
// operation with its error.
func Verify(small, large func(context.Context) error) error {
	looks := func(run func(context.Context) error) (int64, error) {
		c := NewCounter(-1)
		err := run(c)
		return c.Looks(), err
	}
	few, err := looks(small)
	if err != nil {
		return err
	}
	many, err := looks(large)
	if err != nil {
		return err
	}
	if many < few+4 {
		return errors.New("the work does not look at its context as it goes")
	}
	for _, after := range []int64{0, many / 2, many - 1} {
		if err := large(NewCounter(after)); !errors.Is(err, context.Canceled) {
			return errors.Join(errors.New("a cancelled context did not end the work with its error"), err)
		}
	}
	return nil
}
