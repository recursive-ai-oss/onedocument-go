package rtf

import "recursiveai.org/go/onedocument/diag"

// DefaultMaxDepth is the largest number of groups open at once unless
// [WithMaxDepth] says otherwise. Office and mail programs stay far below it.
const DefaultMaxDepth = 1000

type config struct {
	lim   diag.Limits
	depth int
}

// Option configures [NewScanner] and [Parse].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
// MaxPartSize bounds the input of [Parse], MaxXMLNodes the tokens of its tree
// and MaxDefects the defects kept.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithMaxDepth sets the largest number of groups open at once. Zero or less
// means the MaxRecursionDepth of the limits, or else [DefaultMaxDepth];
// values above 10,000 are lowered to it.
func WithMaxDepth(n int) Option { return option(func(c *config) { c.depth = n }) }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	if c.depth <= 0 {
		c.depth = c.lim.Recursion(DefaultMaxDepth)
	}
	c.depth = min(c.depth, 10_000)
	return c
}
