// Package stop ends long loops when their context is done.
package stop

import (
	"context"

	"recursiveai.org/go/onedocument/diag"
)

// every is how many steps of a loop pass between two looks at the context.
const every = 64

// Check is asked at each step of the loops of one operation whether to go on.
// A nil Check never ends anything, so that work without a context carries one
// at no cost. It is for one goroutine at a time.
type Check struct {
	ctx context.Context
	n   uint
	err error
}

// New returns the Check of an operation running under ctx.
func New(ctx context.Context) *Check { return &Check{ctx: ctx} }

// Stopped counts a step and reports whether to end the work.
func (c *Check) Stopped() bool {
	if c == nil {
		return false
	}
	if c.n++; c.err == nil && c.n%every == 0 {
		c.err = c.ctx.Err()
	}
	return c.err != nil
}

// Step is [Check.Stopped] as an error: that of the context once the work is to
// end.
func (c *Check) Step() error {
	if c.Stopped() {
		return c.err
	}
	return nil
}

// Err looks at the context now, without counting a step. It is for the
// boundaries between stages of work.
func (c *Check) Err() error {
	if c == nil {
		return nil
	}
	if c.err == nil {
		c.err = c.ctx.Err()
	}
	return c.err
}

// Result gives back what a reader made, unless the context is done: loops that
// were ended early leave something incomplete, which is not handed out.
func Result[T any](c *Check, made T, loss *diag.LossReport, err error) (T, *diag.LossReport, error) {
	if e := c.Err(); e != nil {
		var none T
		return none, nil, e
	}
	return made, loss, err
}

// Context is the context the check looks at, for work that takes one itself.
func (c *Check) Context() context.Context {
	if c == nil {
		return context.Background()
	}
	return c.ctx
}
