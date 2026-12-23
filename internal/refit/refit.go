// Package refit hands the shapes of a presentation whose text has just been
// written to the layout that paints them, so that their text is fitted again.
package refit

import "context"

type key struct{}

type shape struct {
	part string
	id   uint32
}

// Shapes is a set of shapes, each named by its part and its id.
type Shapes struct{ set map[shape]bool }

// Add puts a shape into the set.
func (s *Shapes) Add(part string, id uint32) {
	if s.set == nil {
		s.set = map[shape]bool{}
	}
	s.set[shape{part, id}] = true
}

// Has reports whether a shape is in the set; a nil set holds none.
func (s *Shapes) Has(part string, id uint32) bool { return s != nil && s.set[shape{part, id}] }

// With returns a context that carries s.
func With(ctx context.Context, s *Shapes) context.Context { return context.WithValue(ctx, key{}, s) }

// From returns the set the context carries, or nil.
func From(ctx context.Context) *Shapes {
	s, _ := ctx.Value(key{}).(*Shapes)
	return s
}
