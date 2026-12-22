// Package pages paints the pages of a Word document.
package pages

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/render"
)

// Paint lays out d and paints its pages: text, tables, headers, footers, notes,
// pictures, shapes and charts. The document is not changed, and must not be
// while Paint runs. It fails with [diag.ErrUnsupported] when there is text and
// no font to draw it with.
//
// [diag.ErrUnsupported]: recursiveai.org/go/onedocument/diag.ErrUnsupported
func Paint(d *document.Document, options ...render.Option) (*render.Document, error) {
	return PaintContext(context.Background(), d, options...)
}

// PaintContext is [Paint], stopping with the context's error when the context
// ends.
func PaintContext(ctx context.Context, d *document.Document, options ...render.Option) (*render.Document, error) {
	if d == nil {
		return nil, errors.New("pages: nil document")
	}
	c := render.NewConfig(options...)
	laid, err := layout.LayoutContext(ctx, d, layout.WithFonts(c.Fonts), layout.WithMaxPages(c.MaxPages))
	if err != nil {
		return nil, err
	}
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	b := &builder{p: render.NewPainter(ctx, options...), parts: map[*markup.Document]*opc.Part{},
		objects: render.Objects{Drawing: d.DrawingResolver(), Charts: render.Charts(d.Package())}}
	for _, s := range stories {
		b.parts[s.Node().Document()] = s.Part()
	}
	for _, page := range laid.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.page(page)
	}
	return b.p.Finish()
}

type builder struct {
	p       *render.Painter
	objects render.Objects
	parts   map[*markup.Document]*opc.Part
	// drawn counts the objects painted of each run of the page, which tells
	// the next one.
	drawn map[markup.Node]int
}

// on is the objects of the part that n is in.
func (b *builder) on(n markup.Node) *render.Objects {
	o := b.objects
	o.Part = b.parts[n.Document()]
	return &o
}

func (b *builder) page(page *layout.Page) {
	b.p.AddPage(page.Width, page.Height)
	b.drawn = map[markup.Node]int{}
	floats := slices.Clone(page.Floats)
	slices.SortStableFunc(floats, func(x, y *layout.Float) int { return cmp.Compare(x.ZOrder, y.ZOrder) })
	for _, f := range floats {
		if f.Behind {
			b.float(f)
		}
	}
	b.p.Fills(page.Fills, false)
	for _, d := range page.Decorations {
		if d.Line != nil {
			b.line(d.Line)
		} else if d.Width > 0 && d.Height > 0 {
			b.p.FillRect(d.Rect, "000000")
		}
	}
	for _, lines := range [][]*layout.Line{page.Header, page.Body, page.Footer, page.Footnotes, page.Endnotes} {
		for _, l := range lines {
			b.line(l)
		}
	}
	for _, tables := range [][]*layout.Table{page.HeaderTables, page.Tables, page.FooterTables, page.NoteTables} {
		b.tables(tables)
	}
	b.p.Fills(page.Fills, true)
	for _, f := range floats {
		if !f.Behind {
			b.float(f)
		}
	}
}

func (b *builder) tables(tables []*layout.Table) {
	for _, t := range tables {
		for _, row := range t.Rows {
			for _, c := range row.Cells {
				for _, l := range c.Lines {
					b.line(l)
				}
				b.tables(c.Tables)
			}
		}
	}
}

func (b *builder) float(f *layout.Float) {
	if !f.Node.IsZero() {
		if f.Node.LocalName() == "anchor" {
			b.p.Graphic(b.on(f.Node), f.Node, f.Rect)
		} else {
			b.p.VML(b.on(f.Node), f.Node, f.Rect)
		}
	}
	b.p.Fills(f.Fills, false)
	for _, l := range f.Lines {
		b.line(l)
	}
	b.tables(f.Tables)
	b.p.Fills(f.Fills, true)
}

// line paints the text of a line and the objects set in it.
func (b *builder) line(l *layout.Line) {
	b.p.Line(l)
	for i := range l.Runs {
		r := &l.Runs[i]
		run, ok := r.Source.(document.Run)
		if r.Kind != layout.ObjectRun || !ok {
			continue
		}
		next := b.drawn[run.Node()]
		b.drawn[run.Node()] = next + 1
		for item := range run.Items() {
			switch item.Kind {
			case document.DrawingItem:
				g, ok := item.Drawing()
				if !ok || g.Floating {
					continue
				}
				if next--; next < 0 {
					height := layout.Length(max(0, min(g.Height, 1<<36))) * 10
					box := layout.Rect{X: r.X, Y: l.Baseline - r.Raise - height, Width: r.Width, Height: height}
					if g.Node().LocalName() == "inline" {
						b.p.Graphic(b.on(g.Node()), g.Node(), box)
					}
				}
			case document.VMLItem:
				for shape := range item.Node().Elements() {
					style, _ := shape.Attr("", "style")
					if shape.LocalName() == "shapetype" || shape.LocalName() == "OLEObject" ||
						strings.Contains(strings.ReplaceAll(style, " ", ""), "position:absolute") {
						continue
					}
					if next--; next < 0 {
						box := layout.Rect{X: r.X, Y: l.Top, Width: r.Width, Height: l.Baseline - r.Raise - l.Top}
						b.p.VML(b.on(shape), shape, box)
					}
				}
			}
			if next < 0 {
				break
			}
		}
	}
}
