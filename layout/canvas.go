package layout

import (
	"math"
	"slices"
)

// Canvas is a page of things at fixed places, which is what laying out a slide
// or a printed sheet gives. It is not changed after it is returned.
type Canvas struct {
	Width, Height Length
	// Blocks are in the order to paint them.
	Blocks []*Block
	// Source is what the page shows, as the package that laid it out describes
	// it.
	Source any
}

// Block is what one object puts on a [Canvas]: a shape, a cell, a set of rules.
// It is painted as Fills that are not Over, then Lines, then Fills that are
// Over, then Strokes, all in the coordinates of the block.
type Block struct {
	// Source is the object the block draws, as the package that laid it out
	// describes it.
	Source any
	// Turns take the coordinates of the block to those of the page, applied in
	// order. Without any they are those of the page.
	Turns []Turn
	// Clip, when set, is the part of the block's coordinates that shows.
	Clip    *Rect
	Fills   []Fill
	Lines   []*Line
	Strokes []Stroke
}

// Place takes a point of the block to the page.
func (b *Block) Place(x, y Length) (Length, Length) {
	for _, t := range b.Turns {
		x, y = t.Apply(x, y)
	}
	return x, y
}

// Angle is the turn of the block on the page, clockwise, in 60000ths of a
// degree, at least 0 and less than a full turn.
func (b *Block) Angle() int32 {
	var a int64
	for _, t := range b.Turns {
		a += int64(t.Angle)
	}
	return int32((a%FullTurn + FullTurn) % FullTurn)
}

// FullTurn is 360 degrees in the unit of [Turn.Angle].
const FullTurn = 360 * 60000

// Turn is a rotation about the point X, Y.
type Turn struct {
	// Angle is clockwise, in 60000ths of a degree as DrawingML writes it.
	Angle int32
	X, Y  Length
}

// Apply turns a point. Quarter turns are exact.
func (t Turn) Apply(x, y Length) (Length, Length) {
	dx, dy := x-t.X, y-t.Y
	switch a := (t.Angle%FullTurn + FullTurn) % FullTurn; a {
	case 0:
	case FullTurn / 4:
		dx, dy = -dy, dx
	case FullTurn / 2:
		dx, dy = -dx, -dy
	case FullTurn / 4 * 3:
		dx, dy = dy, -dx
	default:
		s, c := math.Sincos(float64(a) * math.Pi / (FullTurn / 2))
		fx, fy := float64(dx), float64(dy)
		// The conversions keep the products from being fused.
		dx = Length(math.Round(float64(fx*c) - float64(fy*s)))
		dy = Length(math.Round(float64(fx*s) + float64(fy*c)))
	}
	return t.X + dx, t.Y + dy
}

// Stroke is a straight line that is not a rectangle along the axes, as the
// diagonal of a cell is.
type Stroke struct {
	X1, Y1, X2, Y2, Width Length
	// Color is RRGGBB.
	Color string
	// Dash, when set, holds the lengths of the dashes and the gaps between
	// them in turn.
	Dash []Length
}

// Setter shapes many paragraphs, remembering the fonts it has looked up. It is
// for one goroutine.
type Setter struct {
	fonts *Fonts
	cache *fontCache
}

// Setter returns a setter of paragraphs with the fonts of the set.
func (f *Fonts) Setter() *Setter { return &Setter{f, newFontCache()} }

// Shape is [Fonts.Shape].
func (s *Setter) Shape(p Paragraph) (*Shaped, error) { return s.fonts.shape(p, s.cache) }

// Symbol returns the text and the family to draw text in a symbol font with.
// When the set has no such font, characters that lists commonly use are
// replaced by their Unicode equivalents, the family is empty and the caller
// keeps its own.
func (s *Setter) Symbol(text, family string) (string, string) {
	out, st := (&builder{fonts: s.fonts}).symbol(text, family, &Style{})
	return out, st.Font
}

// Shift moves a line, with all that it draws.
func (l *Line) Shift(dx, dy Length) { l.move(dx, dy) }

// Decorate returns the rectangles that the styles of a line's runs paint:
// highlight and fill under the text, underlines, and strikes over it.
func (l *Line) Decorate() []Fill {
	c := *l
	c.Baseline -= c.Top
	c.Top = 0
	f := decorate(&paraBlock{}, &c, 0)
	var out []Fill
	for layer := range uint8(layers) {
		for _, r := range f.fills {
			if r.layer == layer && r.Width > 0 && r.Height > 0 && r.Color != "" {
				r.Y += l.Top
				r.Over = layer == layerOver
				out = append(out, r.Fill)
			}
		}
	}
	return out
}

// Clone returns a copy of the line that can be moved without moving l.
func (l *Line) Clone() *Line {
	out := *l
	out.Words = slices.Clone(l.Words)
	out.Runs = slices.Clone(l.Runs)
	if l.Label != nil {
		label := *l.Label
		out.Label = &label
	}
	return &out
}
