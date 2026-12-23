package render

import (
	"context"
	"errors"
	"image/color"
	"math"
	"slices"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
)

// Painter builds a [Document] page by page. Things are painted in the order of
// the calls, on the page added last. It is for one goroutine.
type Painter struct {
	ctx    context.Context
	cfg    Config
	doc    *Document
	list   *onerender.DisplayList
	setter *layout.Setter
	faces  map[*onefont.Face]*onerender.FontFace
	cache  map[pictureKey]*picture
	budget int // pixels still to be decoded
	id     onerender.ItemID
	found  map[Condition]bool
	err    error

	owners map[any]uint32
	// depth counts the elements of the structure that are open.
	depth    int
	tags     uint16
	anchored map[string]bool
}

// NewPainter starts a document without pages.
func NewPainter(ctx context.Context, options ...Option) *Painter {
	c := NewConfig(options...)
	return &Painter{ctx: ctx, cfg: c, doc: &Document{localLinks: c.LocalLinks}, setter: c.Fonts.Setter(),
		faces: map[*onefont.Face]*onerender.FontFace{}, cache: map[pictureKey]*picture{},
		budget: maxDocumentPixels, found: map[Condition]bool{},
		owners: map[any]uint32{}, anchored: map[string]bool{}}
}

// AddPage starts a page of the given size.
func (p *Painter) AddPage(width, height layout.Length) {
	p.list = onerender.NewDisplayList()
	p.doc.Pages = append(p.doc.Pages, &Page{Width: width, Height: height, List: p.list})
}

// Report records a condition.
func (p *Painter) Report(c Condition) { p.found[c] = true }

// Finish returns the document. It fails when the context ended or a page holds
// more than a display list takes.
func (p *Painter) Finish() (*Document, error) {
	if p.err != nil {
		return nil, p.err
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	for _, page := range p.doc.Pages {
		if err := page.List.Validate(); err != nil {
			return nil, listError(err)
		}
	}
	for c := range p.found {
		p.doc.Conditions = append(p.doc.Conditions, c)
	}
	slices.Sort(p.doc.Conditions)
	p.doc.Report.PageCount = len(p.doc.Pages)
	return p.doc, nil
}

func (p *Painter) next() onerender.ItemID {
	p.id++
	return p.id
}

// The display list is in CSS pixels, three quarters of a point.
const (
	pxPerLength = 4.0 / 3 / float64(layout.Point)
	pxPerEMU    = 1.0 / 9525
)

func px(l layout.Length) float64 { return float64(float64(l) * pxPerLength) }

func pxRect(r layout.Rect) onerender.Rect {
	return onerender.Rect{X: px(r.X), Y: px(r.Y), W: px(r.Width), H: px(r.Height)}
}

func rgba(c color.NRGBA) onerender.Color {
	return onerender.Color{R: float32(c.R) / 255, G: float32(c.G) / 255, B: float32(c.B) / 255, A: float32(c.A) / 255}
}

func solid(c color.NRGBA) onerender.Paint {
	return onerender.Paint{Kind: onerender.PaintSolid, Color: rgba(c)}
}

// hexColor reads RRGGBB, black for anything else.
func hexColor(s string) color.NRGBA {
	c := color.NRGBA{A: 255}
	if len(s) != 6 {
		return c
	}
	var v uint32
	for i := range 6 {
		d := s[i]
		switch {
		case d >= '0' && d <= '9':
			d -= '0'
		case d >= 'a' && d <= 'f':
			d -= 'a' - 10
		case d >= 'A' && d <= 'F':
			d -= 'A' - 10
		default:
			return c
		}
		v = v<<4 | uint32(d)
	}
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

// matrix is an affine map as CSS writes it: x' = a x + c y + e and
// y' = b x + d y + f.
type matrix = onerender.Matrix

var identity = matrix{1, 0, 0, 1, 0, 0}

func translate(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y} }
func scaling(x, y float64) matrix   { return matrix{x, 0, 0, y, 0, 0} }

// turning rotates clockwise by an angle in 60000ths of a degree; quarter turns
// are exact.
func turning(angle int32) matrix {
	t := layout.Turn{Angle: angle}
	x, y := t.Apply(layout.Length(1e9), 0)
	c, s := float64(x)/1e9, float64(y)/1e9
	return matrix{c, s, -s, c, 0, 0}
}

// mul applies the maps from the last to the first.
func mul(ms ...matrix) matrix {
	out := identity
	for _, m := range ms {
		out = out.Mul(m)
	}
	return out
}

// within runs paint with the map in force. A map that flattens everything, or
// is not finite, paints nothing.
func (p *Painter) within(m matrix, paint func()) {
	for _, v := range m {
		if math.IsNaN(v) || math.Abs(v) > 1e9 {
			return
		}
	}
	if m == identity {
		paint()
		return
	}
	if float64(m[0]*m[3])-float64(m[1]*m[2]) == 0 {
		return
	}
	p.list.PushTransform(p.next(), m)
	paint()
	p.list.PopTransform()
}

// clipped runs paint inside the path.
func (p *Painter) clipped(path onerender.Path, rule onerender.FillRule, paint func()) {
	p.list.PushClipPath(p.next(), path, rule)
	paint()
	p.list.PopClip()
}

// filtered runs paint in a layer that the operations are applied to.
func (p *Painter) filtered(ops []onerender.FilterOp, paint func()) {
	if len(ops) == 0 {
		paint()
		return
	}
	p.list.PushFilter(p.next(), ops)
	paint()
	p.list.PopFilter()
}

func (p *Painter) fillPath(path onerender.Path, rule onerender.FillRule, paint onerender.Paint) {
	if len(path.Verbs) > 0 {
		p.list.FillPath(p.next(), path, rule, paint)
	}
}

// FillRect paints a rectangle in a colour written RRGGBB.
func (p *Painter) FillRect(r layout.Rect, hex string) {
	p.list.FillRect(p.next(), pxRect(r), solid(hexColor(hex)))
}

// listError is what a display list refused.
func listError(err error) error {
	if errors.Is(err, onerender.ErrLimit) {
		return diag.NewError(diag.ErrLimit, "render.page-content", diag.Location{}, err.Error())
	}
	return err
}
