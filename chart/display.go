package chart

import (
	"image/color"
	"math"

	"recursiveai.org/go/onedocument/layout"
)

// Fonts measures text. *Fonts of the layout package is one.
type Fonts interface {
	// MeasureText returns the advance width of a line of text and the room it
	// takes above and below its baseline, all in points like size.
	MeasureText(text, family string, size float64, bold, italic bool) (width, ascent, descent float64)
}

// estimate stands in for fonts that were not given: every character is half an
// em wide.
type estimate struct{}

func (estimate) MeasureText(text, family string, size float64, bold, italic bool) (float64, float64, float64) {
	n := 0
	for range text {
		n++
	}
	return float64(float64(n)*size) * 0.5, float64(size * 0.95), float64(size * 0.27)
}

// Pos is a position in points from the top left corner of the chart.
type Pos struct{ X, Y float64 }

// Rect is a rectangle in points.
type Rect struct{ X, Y, Width, Height float64 }

func (r Rect) right() float64  { return r.X + r.Width }
func (r Rect) bottom() float64 { return r.Y + r.Height }

// SegmentKind says what a [Segment] does.
type SegmentKind uint8

// The segment kinds.
const (
	MoveTo SegmentKind = iota
	LineTo
	// CubicTo draws a Bézier curve with the control points P[0] and P[1] to
	// P[2].
	CubicTo
	ClosePath
)

// Segment is one step of a [Path]. MoveTo and LineTo go to P[0].
type Segment struct {
	Kind SegmentKind
	P    [3]Pos
}

// Path is a sequence of subpaths, each begun by a MoveTo.
type Path []Segment

func (p *Path) move(x, y float64) { *p = append(*p, Segment{Kind: MoveTo, P: [3]Pos{{x, y}}}) }
func (p *Path) line(x, y float64) { *p = append(*p, Segment{Kind: LineTo, P: [3]Pos{{x, y}}}) }
func (p *Path) close()            { *p = append(*p, Segment{Kind: ClosePath}) }

func (p *Path) cubic(a, b, c Pos) { *p = append(*p, Segment{Kind: CubicTo, P: [3]Pos{a, b, c}}) }

func rectPath(x, y, w, h float64) Path {
	var p Path
	p.move(x, y)
	p.line(x+w, y)
	p.line(x+w, y+h)
	p.line(x, y+h)
	p.close()
	return p
}

// arc appends the arc around (cx, cy) from angle a to angle b, in radians
// clockwise from twelve o'clock, starting with a line to its first point, or
// a move when the path is empty.
func (p *Path) arc(cx, cy, r, a, b float64, start bool) {
	at := func(t float64) (Pos, Pos) {
		s, c := math.Sin(t), math.Cos(t)
		return Pos{cx + float64(r*s), cy - float64(r*c)}, Pos{float64(r * c), float64(r * s)}
	}
	from, d := at(a)
	if start {
		p.move(from.X, from.Y)
	} else {
		p.line(from.X, from.Y)
	}
	// Splitting at the quarter turns puts the ends of curves on the extremes.
	for steps := 0; steps < 16 && math.Abs(b-a) > 1e-9; steps++ {
		const quarter = math.Pi / 2
		var next float64
		if b > a {
			next = min(b, (math.Floor(a/quarter+1e-9)+1)*quarter)
		} else {
			next = max(b, (math.Ceil(a/quarter-1e-9)-1)*quarter)
		}
		to, e := at(next)
		k := 4.0 / 3 * math.Tan((next-a)/4)
		p.cubic(Pos{from.X + float64(k*d.X), from.Y + float64(k*d.Y)}, Pos{to.X - float64(k*e.X), to.Y - float64(k*e.Y)}, to)
		a, from, d = next, to, e
	}
}

func circlePath(cx, cy, r float64) Path {
	var p Path
	p.arc(cx, cy, r, 0, 2*math.Pi, true)
	p.close()
	return p
}

// Bounds returns the smallest rectangle that holds the path.
func (p Path) Bounds() Rect {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	add := func(q Pos) { x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y) }
	var at Pos
	for _, s := range p {
		switch s.Kind {
		case MoveTo, LineTo:
			at = s.P[0]
			add(at)
		case CubicTo:
			for i := 1; i <= 16; i++ {
				t := float64(float64(i) / 16)
				u := 1 - t
				a, b, c, d := float64(u*u*u), float64(3*u*u*t), float64(3*u*t*t), float64(t*t*t)
				add(Pos{float64(a*at.X) + float64(b*s.P[0].X) + float64(c*s.P[1].X) + float64(d*s.P[2].X),
					float64(a*at.Y) + float64(b*s.P[0].Y) + float64(c*s.P[1].Y) + float64(d*s.P[2].Y)})
			}
			at = s.P[2]
		}
	}
	if x1 < x0 {
		return Rect{}
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Paint fills a path: with Color, or with Gradient or Pattern when one is set,
// in which case Color is the first stop or the foreground of the pattern.
type Paint struct {
	Color    color.NRGBA
	Gradient *Gradient
	Pattern  *Pattern
}

// Pattern is a preset pattern of DrawingML (ST_PresetPatternVal, such as
// "dkHorz") in two colours.
type Pattern struct {
	Preset                 string
	Foreground, Background color.NRGBA
}

// Gradient is a gradient across the bounds of the path it fills.
type Gradient struct {
	Stops []Stop
	// Angle turns a linear gradient, in degrees clockwise from left to right.
	Angle float64
	// Radial gradients run from the middle outwards.
	Radial bool
}

// Stop is a colour at a position from 0 to 1 along a gradient.
type Stop struct {
	Position float64
	Color    color.NRGBA
}

// Stroke draws along a path.
type Stroke struct {
	Color color.NRGBA
	Width float64
	// Dash is the lengths of dashes and gaps in turn; nil is a solid line.
	Dash []float64
}

// Text is one line of text.
type Text struct {
	Text string
	// X and Y are the start of the baseline.
	X, Y float64
	// Width, Ascent and Descent are what [Fonts] measured.
	Width, Ascent, Descent float64
	Family                 string
	Size                   float64
	Bold, Italic           bool
	Color                  color.NRGBA
	// Rotation turns the text about (X, Y), in degrees clockwise.
	Rotation float64
}

// Bounds returns the rectangle that holds the turned text.
func (t *Text) Bounds() Rect {
	s, c := math.Sin(t.Rotation*math.Pi/180), math.Cos(t.Rotation*math.Pi/180)
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, x := range [2]float64{0, t.Width} {
		for _, y := range [2]float64{-t.Ascent, t.Descent} {
			px, py := t.X+float64(x*c)-float64(y*s), t.Y+float64(x*s)+float64(y*c)
			x0, y0, x1, y1 = min(x0, px), min(y0, py), max(x1, px), max(y1, py)
		}
	}
	return Rect{x0, y0, x1 - x0, y1 - y0}
}

// Item is one thing to draw: a path with a fill, a stroke or both, or a piece
// of text.
type Item struct {
	Path   Path
	Fill   *Paint
	Stroke *Stroke
	Text   *Text
}

// Drawing is a chart laid out.
type Drawing struct {
	Width, Height float64
	// ChartArea is the whole chart; PlotArea the inner plot area, without tick
	// labels. Title and Legend are nil when there is none.
	ChartArea, PlotArea Rect
	Title, Legend       *Rect
	// Items are what to draw, in paint order.
	Items []Item
	// Description names the chart for readers that do not see it: its title,
	// else the name of its first series. A frame that shows the chart may carry
	// a better one, see [Embedded].
	Description string
	// Notes say what was left out or drawn differently from Office.
	Notes []string
	// Substitutions are the families of the chart's text that the fonts of
	// [WithFonts] did not have, sorted by the name asked for. They are known
	// when the fonts are a *layout.Fonts, or have its Substitute method.
	Substitutions []layout.Substitution
}
