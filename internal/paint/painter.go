package paint

import (
	"context"
	"errors"
	"image/color"
	"math"
	"slices"
	"strings"

	"recursiveai.org/go/onefont"
	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/internal/pagesink"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

// Painter builds a [Book] page by page. Things are painted in the order of
// the calls, on the page added last. It is for one goroutine.
type Painter struct {
	ctx      context.Context
	cfg      Config
	doc      *Book
	list     *onerender.DisplayList
	setter   textset.Setter
	faces    map[*onefont.Face]*onerender.FontFace
	cache    map[pictureKey]*picture
	contents map[contentKey]*picture
	budget   int // pixels still to be decoded
	// patternRects is how many rectangles cell patterns may still add to the page.
	patternRects int
	id           onerender.ItemID
	found        map[Condition]bool
	// reported are the diagram frames recorded already.
	reported map[markup.Node]bool
	// linear keeps the linear form of an equation, which every one of its runs
	// is tagged with.
	linear map[*layout.MathSource]string
	err    error

	owners map[any]uint32
	// depth counts the elements of the structure that are open.
	depth    int
	tags     uint16
	anchored map[string]bool

	// stream, when set, takes each page as the next one starts.
	// The room in which a glyph run is put together.
	glyphs   []uint16
	xs, ys   []float64
	clusters []int32

	stream *pagesink.PDF
	file   PDF
	// spare is the emptied list of a page already written to the stream.
	spare *onerender.DisplayList
}

// NewPainter starts a document without pages.
func NewPainter(ctx context.Context, c Config) *Painter {
	return &Painter{ctx: ctx, cfg: c, doc: &Book{LocalLinks: c.LocalLinks}, setter: textset.NewSetter(c.Fonts),
		faces: map[*onefont.Face]*onerender.FontFace{}, cache: map[pictureKey]*picture{}, contents: map[contentKey]*picture{},
		budget: maxDocumentPixels, found: map[Condition]bool{}, reported: map[markup.Node]bool{},
		owners: map[any]uint32{}, anchored: map[string]bool{}, stream: pagesink.PDFFrom(ctx)}
}

// AddPage starts a page of the given size.
func (p *Painter) AddPage(width, height layout.Length) {
	if p.stream != nil {
		p.flush()
	}
	// A list whose page has been written serves the next page, which saves
	// growing one anew for every page.
	if p.list = p.spare; p.list == nil {
		p.list = onerender.NewDisplayList()
	}
	p.spare = nil
	p.patternRects = maxPatternRects
	p.doc.Pages = append(p.doc.Pages, &Page{Width: width, Height: height, List: p.list})
}

// List is that of the page added last, nil before the first.
func (p *Painter) List() *onerender.DisplayList { return p.list }

// NewID is an id no item of the document has yet, for what is added to
// [Painter.List].
func (p *Painter) NewID() onerender.ItemID { return p.next() }

// Report records a condition.
func (p *Painter) Report(c Condition) { p.found[c] = true }

// ReportLayout records what the layout of the pages noted and which fonts it
// substituted.
func (p *Painter) ReportLayout(notes []string, substitutions []layout.Substitution) {
	p.doc.Notes = append(p.doc.Notes, notes...)
	p.doc.Substitutions = append(p.doc.Substitutions, substitutions...)
}

// substituted records the fonts that were replaced in text set while painting.
func (p *Painter) substituted(subs []layout.Substitution) {
	for _, s := range subs {
		if !slices.ContainsFunc(p.doc.Substitutions, func(o layout.Substitution) bool { return o.Requested == s.Requested }) {
			p.doc.Substitutions = append(p.doc.Substitutions, s)
		}
	}
}

// Finish returns the document. It fails when the context ended or a page holds
// more than a display list takes.
func (p *Painter) Finish() (*Book, error) {
	if p.err != nil {
		return nil, p.err
	}
	if err := p.ctx.Err(); err != nil {
		return nil, err
	}
	if p.stream == nil {
		for _, page := range p.doc.Pages {
			if err := page.List.Validate(); err != nil {
				return nil, listError(err)
			}
		}
	} else if err := p.close(); err != nil {
		return nil, err
	}
	for c := range p.found {
		p.doc.Conditions = append(p.doc.Conditions, c)
	}
	slices.Sort(p.doc.Conditions)
	slices.Sort(p.doc.Notes)
	p.doc.Notes = slices.Compact(p.doc.Notes)
	slices.SortStableFunc(p.doc.Substitutions, func(a, b layout.Substitution) int { return strings.Compare(a.Requested, b.Requested) })
	p.doc.Substitutions = slices.CompactFunc(p.doc.Substitutions, func(a, b layout.Substitution) bool { return a.Requested == b.Requested })
	p.doc.Report.PageCount = len(p.doc.Pages)
	return p.doc, nil
}

func (p *Painter) next() onerender.ItemID {
	p.id++
	return p.id
}

// flush writes the last page to the file and drops what it holds. A failure is
// kept for Finish.
func (p *Painter) flush() {
	n := len(p.doc.Pages)
	if n == 0 || p.err != nil {
		return
	}
	page := p.doc.Pages[n-1]
	if err := page.List.Validate(); err != nil {
		p.err = listError(err)
		return
	}
	if p.file == nil {
		if p.file, p.err = NewPDF(p.ctx, p.doc, p.stream.Options); p.err != nil {
			return
		}
	}
	p.err = p.file.AddPage(n-1, page)
	if p.err == nil {
		page.List.Clear()
		p.spare = page.List
	}
	page.List, page.Headings, page.Anchors = nil, nil, nil
}

// close writes what is left of a streamed file.
func (p *Painter) close() error {
	if len(p.doc.Pages) == 0 {
		return diag.NewError(diag.ErrInvalid, "render.no-pages", diag.Location{}, "there is no page to write")
	}
	if p.flush(); p.err != nil {
		return p.err
	}
	if err := p.file.Finish(p.stream.W); err != nil {
		return err
	}
	p.stream.Done = true
	return nil
}

// The display list is in CSS pixels, three quarters of a point.
const (
	pxPerLength = 4.0 / 3 / float64(layout.Point)
	pxPerEMU    = 1.0 / 9525
)

// Px is a length in CSS pixels.
func Px(l layout.Length) float64 { return float64(float64(l) * pxPerLength) }

func pxRect(r layout.Rect) onerender.Rect {
	return onerender.Rect{X: Px(r.X), Y: Px(r.Y), W: Px(r.Width), H: Px(r.Height)}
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
