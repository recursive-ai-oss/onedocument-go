package stop

import "iter"

// Seq is seq that ends early once c has stopped.
func Seq[T any](c *Check, seq iter.Seq[T]) iter.Seq[T] {
	return func(yield func(T) bool) {
		seq(func(v T) bool { return !c.Stopped() && yield(v) })
	}
}
