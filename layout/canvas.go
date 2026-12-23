package layout

import (
	"math"
	"strings"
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

// setter is textset.Setter.
type setter struct {
	fonts *Fonts
	cache *fontCache
}

// Shape shapes a paragraph as [Fonts.Shape] does.
func (s *setter) Shape(p Paragraph) (*Shaped, error) { return s.fonts.shape(p, s.cache) }

// Aligned returns sh set with another alignment, without shaping it again:
// only the setting of lines reads the alignment. ok is false for a paragraph
// shaped in windows, which keeps its own.
func (s *setter) Aligned(sh *Shaped, align Align) (*Shaped, bool) {
	if sh.long != nil {
		return nil, false
	}
	if sh.p.Align == align {
		return sh, true
	}
	c := *sh
	c.p.Align = align
	return &c, true
}

// Symbol returns the text and the family to draw text in a symbol font with.
// When the set has no such font, characters that lists commonly use are
// replaced by their Unicode equivalents, the family is empty and the caller
// keeps its own.
func (s *setter) Symbol(text, family string) (string, string) {
	if m, ok := symbolBullets[strings.ToLower(family)]; ok && s.fonts.find(family, false, false) == nil {
		return strings.Map(func(r rune) rune {
			if to, ok := m[r|0xF000]; ok {
				return to
			}
			return r
		}, text), ""
	}
	return text, family
}

// The characters of the Symbol and Wingdings fonts that lists commonly use, for
// when the font is not there.
var symbolBullets = map[string]map[rune]rune{
	"symbol":    {0xF0B7: '•', 0xF0A8: '♦', 0xF0D8: 'Ø', 0xF02D: '−'},
	"wingdings": {0xF0A7: '▪', 0xF0FC: '✓', 0xF0D8: '➢', 0xF076: '❖', 0xF0A8: '◻', 0xF06C: '●', 0xF06E: '■', 0xF071: '❑'},
}

// Fill is a filled rectangle.
type Fill struct {
	Rect
	// Color is RRGGBB.
	Color string
	// Over puts the rectangle over the text, as a strike-through is.
	Over bool
}

// Decorations returns the rectangles that the styles of a line's runs paint:
// highlight and fill under all else of the text, underlines, and strikes, which
// go over it.
// The rules of the line's equations are among the strikes, and their strokes
// are set in [Line.Strokes].
func (l *Line) Decorations() (highlights, underlines, strikes []Fill) {
	add := func(to *[]Fill, x, y, w, h Length, color string) {
		*to = append(*to, Fill{Rect: Rect{x, y, w, h}, Color: color})
	}
	if len(l.Equations) > 0 {
		// Their strokes are set on the line, their rules go over the text.
		paintMath(l, func(x, y, w, h Length, color string) { add(&strikes, x, y, w, h, color) })
	}
	for i := range l.Runs {
		r := &l.Runs[i]
		st := r.Style
		if st.Fill != "" {
			add(&highlights, r.X, l.Top, r.Width, l.Height, st.Fill)
		}
		if st.Highlight != "" {
			add(&highlights, r.X, l.Top, r.Width, l.Height, st.Highlight)
		}
		color := func(c string) string {
			if c != "" {
				return c
			}
			if st.Color != "" {
				return st.Color
			}
			return "000000"
		}
		base := l.Baseline - r.Raise
		thick := max(r.Size/20, Point/4)
		if st.Underline != "" {
			h := thick
			if st.Underline == "thick" {
				h *= 2
			}
			add(&underlines, r.X, base+r.Size/10-h/2, r.Width, h, color(st.UnderlineColor))
			if st.Underline == "double" {
				add(&underlines, r.X, base+r.Size/10+h+h/2, r.Width, h, color(st.UnderlineColor))
			}
		}
		strike := base - r.Size/4
		if st.Strike {
			add(&strikes, r.X, strike-thick/2, r.Width, thick, color(""))
		}
		if st.DoubleStrike {
			add(&strikes, r.X, strike-thick*3/2, r.Width, thick, color(""))
			add(&strikes, r.X, strike+thick/2, r.Width, thick, color(""))
		}
	}
	return highlights, underlines, strikes
}

// Decorate returns what [Line.Decorations] does in the order to paint it, the
// strikes marked as going over the text and what paints nothing left out.
func (l *Line) Decorate() []Fill {
	highlights, underlines, strikes := l.Decorations()
	var out []Fill
	for i, list := range [][]Fill{highlights, underlines, strikes} {
		for _, r := range list {
			if r.Width > 0 && r.Height > 0 && r.Color != "" {
				r.Over = i == 2
				out = append(out, r)
			}
		}
	}
	return out
}
