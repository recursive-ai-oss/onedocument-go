package sheets

import (
	"strings"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

type vmlPart struct{ part *opc.Part }

// chartPlan is the one page of a chart sheet: its drawing fills the room
// inside the margins. Chart sheets print landscape unless they say otherwise.
func (b *builder) chartPlan(s *spreadsheet.Sheet, maxPages int) (*plan, error) {
	var root markup.Node
	if part := s.Part(); part != nil {
		data, err := part.Data()
		if err != nil {
			return nil, err
		}
		if doc, err := markup.Parse(data); err == nil {
			root = doc.Root()
		} else {
			b.note("layout.drawing")
		}
	}
	setup, margins := root.Child(nsMain, "pageSetup"), root.Child(nsMain, "pageMargins")
	m := spreadsheet.PageSetup{Orientation: attr(setup, "orientation"), PaperSize: integer(setup, "paperSize", 1, 0, 1<<20)}
	if m.Orientation != "portrait" {
		m.Orientation = "landscape"
	}
	if !margins.IsZero() {
		m.Margins = &spreadsheet.PageMargins{Left: number(margins, "left", 0.7), Right: number(margins, "right", 0.7),
			Top: number(margins, "top", 0.75), Bottom: number(margins, "bottom", 0.75),
			Header: number(margins, "header", 0.3), Footer: number(margins, "footer", 0.3)}
	}
	p := &plan{s: s, setup: readSetup(root, m), scale: 100, chart: true}
	if err := b.readObjects(p, root); err != nil {
		return nil, err
	}
	if maxPages > 0 {
		p.tiles = []tile{{}}
	} else {
		b.note("layout.page-limit")
	}
	return p, nil
}

func (b *builder) chartPage(p *plan, pageNumber, pages int) (*layout.Canvas, error) {
	m := &p.setup
	box := layout.Rect{X: m.left, Y: m.top, Width: max(0, m.width-m.left-m.right), Height: max(0, m.height-m.top-m.bottom)}
	page := &layout.Canvas{Width: m.width, Height: m.height, Source: &Page{Sheet: p.src, Number: pageNumber}}
	for _, o := range p.objects {
		clip := box
		page.Blocks = append(page.Blocks, &layout.Block{Clip: &clip,
			Source: &Object{Sheet: p.src, Anchor: o.node, Drawing: o.part, Box: box, Area: box, Scale: 100}})
	}
	marks, err := b.headerFooter(p, true, pageNumber, pages)
	if err != nil {
		return nil, err
	}
	page.Blocks = append(page.Blocks, marks...)
	return page, nil
}

// HeaderPicture is the Source of the block of a picture in a header or footer.
// The block is empty: the painter draws the picture of Shape, a v:shape of the
// legacy drawing Part, in Box.
type HeaderPicture struct {
	Sheet *spreadsheet.Sheet
	Part  *opc.Part
	Shape markup.Node
	Box   layout.Rect
}

// headerPicture finds the shape of the picture of a section, such as "LH" or
// "CFFIRST", and its size.
func (b *builder) headerPicture(p *plan, id string) *HeaderPicture {
	if p.pictures == nil {
		p.pictures = map[string]*HeaderPicture{}
		root := p.s.Node()
		if p.chart {
			if data, err := p.s.Part().Data(); err == nil {
				if doc, err := markup.Parse(data); err == nil {
					root = doc.Root()
				}
			}
		}
		if doc, v := b.vml(p, root, "legacyDrawingHF"); doc != nil {
			for shape := range doc.Root().Elements() {
				if !shape.Is(nsVML, "shape") {
					continue
				}
				name, _ := shape.Attr("", "id")
				style, _ := shape.Attr("", "style")
				var w, h float64
				for item := range strings.SplitSeq(style, ";") {
					key, value, _ := strings.Cut(item, ":")
					if size, ok := measure(strings.TrimSpace(value)); ok {
						switch strings.TrimSpace(key) {
						case "width":
							w = size
						case "height":
							h = size
						}
					}
				}
				if w > 0 && h > 0 {
					p.pictures[name] = &HeaderPicture{Sheet: p.src, Part: v.part, Shape: shape,
						Box: layout.Rect{Width: layout.Pt(min(w, 5000)), Height: layout.Pt(min(h, 5000))}}
				}
			}
		}
	}
	return p.pictures[id]
}

// Shading is the Source of the block of a cell's fill that is more than one
// colour: a pattern or a gradient. Box is the whole cell or merged range, which
// a gradient spans, and the block's clip the part that is printed on the page.
// The block's fill is one colour that stands for it, for a painter that draws
// nothing finer.
type Shading struct {
	Cell Cell
	Box  layout.Rect
	// Pattern is a pattern type of ECMA-376 Part 1, 18.18.55, in Foreground on
	// Background, each RRGGBB or "". It is "" for a gradient.
	Pattern                string
	Foreground, Background string
	// Gradient is the gradient as the style has it, and Colors those of its
	// stops, RRGGBB.
	Gradient *spreadsheet.Gradient
	Colors   []string
}

func (b *builder) shading(st *cellStyle, cell Cell, box layout.Rect) *Shading {
	f := st.Fill
	if g := f.Gradient; g != nil {
		out := &Shading{Cell: cell, Box: box, Gradient: g}
		for _, stop := range g.Stops {
			out.Colors = append(out.Colors, b.color(stop.Color, ""))
		}
		return out
	}
	if f.Pattern == "" || f.Pattern == "none" || f.Pattern == "solid" {
		return nil
	}
	return &Shading{Cell: cell, Box: box, Pattern: f.Pattern,
		Foreground: b.color(f.Foreground, "000000"), Background: b.color(f.Background, "FFFFFF")}
}
