package schema

import (
	"iter"

	"recursiveai.org/go/onedocument/markup"
)

// Views iterates over the children of n with the given name, as views of type V.
func Views[V ~struct{ Node markup.Node }](n markup.Node, space, local string) iter.Seq[V] {
	return func(yield func(V) bool) {
		for c := range Each(n, space, local) {
			if !yield(V{Node: c}) {
				return
			}
		}
	}
}
