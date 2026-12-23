// Package slides paints the slides of a presentation.
//
// Writing the first page as PNG. A Result also writes PDF, SVG and other
// pictures; package render has the options.
//
//	m, err := presentation.OpenFile("deck.pptx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	result, err := slides.Paint(m)
//	if err != nil {
//		return err
//	}
//	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
//		return err
//	}
package slides

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/embedfonts/slidefonts"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/internal/slidecache"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	slidelayout "recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/smartart"
)

// Paint paints one page for each slide of p that is shown, at the size of the
// slide: the background, the shapes of the master and layout, then the
// slide's own. [render.WithOutput] also prints notes pages and handouts. In
// the structure of the document a title is a heading, bulleted text a list,
// and tables and described pictures what they are; the shapes of masters and
// layouts are decoration. The presentation is not changed, and must not be
// while Paint runs. It fails with [diag.ErrUnsupported] when there is text and
// no font to draw it with, and with [diag.ErrInvalid] for a number of slides
// on a handout page that is not offered.
//
// [diag.ErrUnsupported]: recursiveai.org/go/onedocument/diag.ErrUnsupported
// [diag.ErrInvalid]: recursiveai.org/go/onedocument/diag.ErrInvalid
func Paint(p *presentation.Presentation, options ...render.Option) (*render.Result, error) {
	return PaintContext(context.Background(), p, options...)
}

// PaintContext is [Paint], stopping with the context's error when the context
// ends.
func PaintContext(ctx context.Context, p *presentation.Presentation, options ...render.Option) (*render.Result, error) {
	if p == nil {
		return nil, errors.New("slides: nil presentation")
	}
	c, err := paint.NewConfig(options)
	if err != nil {
		return nil, err
	}
	outputs := c.Outputs
	if len(outputs) == 0 {
		outputs = []paint.Output{paint.Slides}
	}
	if len(outputs) > 3 {
		return nil, diag.NewError(diag.ErrInvalid, "render.option", diag.Location{}, "too many outputs are asked for")
	}
	if c.PerPage == 0 {
		c.PerPage = 6
	}
	if _, ok := grids[c.PerPage]; !ok {
		return nil, diag.NewError(diag.ErrInvalid, "render.option", diag.Location{},
			"a handout page holds 1, 2, 3, 4, 6 or 9 slides")
	}
	// The fonts the presentation embeds draw its charts and diagrams too.
	refused := false
	if !c.NoEmbeddedFonts {
		c.Fonts, refused = slidefonts.Prefer(p, c.Fonts)
	}
	settings := []slidelayout.Option{slidelayout.WithoutEmbeddedFonts(), slidelayout.WithFonts(c.Fonts), slidelayout.WithMaxPages(c.MaxPages),
		slidelayout.WithAutofit(c.Autofit), slidelayout.WithTime(c.Time), slidelayout.WithDiagrams(c.Diagrams)}
	if c.Hidden {
		settings = append(settings, slidelayout.WithHiddenSlides())
	}
	resolved := &presentation.ResolveCache{}
	laid, err := slidelayout.LayoutContext(slidecache.With(ctx, p, resolved), p, settings...)
	if err != nil {
		return nil, err
	}
	b := &builder{p: paint.NewPainter(ctx, c), pres: p, resolved: resolved, charts: paint.Charts(p.Package()),
		setter: textset.NewSetter(c.Fonts), numbers: map[*presentation.Slide]int{}}
	b.p.ReportLayout(laid.Notes, laid.Substitutions)
	if refused {
		b.p.Report(paint.EmbeddedFontRefused)
	}
	title, language := "", ""
	if props, err := p.Properties(); err == nil {
		title, _ = props.Get(docprops.Title)
		language, _ = props.Get(docprops.Language)
	}
	b.p.Describe(title, language)
	number := 0
	for s := range p.Slides() {
		number++
		b.numbers[s] = number
		if s.Hidden() && !c.Hidden {
			b.p.Counts().HiddenSkipped++
		}
	}
	pages := 0
	room := func() error {
		if pages++; pages > c.MaxPages {
			return diag.NewError(diag.ErrLimit, "render.page-count", diag.Location{}, "the presentation prints too many pages")
		}
		return ctx.Err()
	}
	for _, output := range outputs {
		switch output {
		case paint.Slides:
			for _, page := range laid.Pages {
				if err := room(); err != nil {
					return nil, err
				}
				b.p.AddPage(page.Width, page.Height)
				b.p.ReserveBlocks(page.Blocks)
				if s, ok := page.Source.(*presentation.Slide); ok {
					b.p.Anchor(anchorName(b.numbers[s]), 0)
					b.p.Heading(1, titleOf(s), 0)
				}
				b.page(page)
				b.p.Counts().SlidePages++
			}
		case paint.NotesPages:
			for _, page := range laid.Pages {
				if err := room(); err != nil {
					return nil, err
				}
				b.notes(page)
				b.p.Counts().NotesPages++
			}
		case paint.Handouts:
			for at := 0; at < len(laid.Pages); at += c.PerPage {
				if err := room(); err != nil {
					return nil, err
				}
				b.handout(laid.Pages[at:min(at+c.PerPage, len(laid.Pages))], c.PerPage)
			}
		default:
			return nil, diag.NewError(diag.ErrInvalid, "render.option", diag.Location{}, "there is no such output")
		}
	}
	return finish(b.p)
}

type builder struct {
	p      *paint.Painter
	pres   *presentation.Presentation
	charts paint.ChartLookup
	setter textset.Setter
	res    *presentation.Resolution
	// resolved is what layout read of the layouts and masters.
	resolved *presentation.ResolveCache
	// themed resolves the colours of the slide being painted.
	themed  drawing.ColorContext
	slide   *presentation.Slide
	numbers map[*presentation.Slide]int
	// lists holds the paragraphs that have a bullet or number.
	lists map[markup.Node]bool
	// diagram is the frame whose shapes follow.
	diagram *slidelayout.Object
}

func anchorName(slide int) string { return "slide." + strconv.Itoa(slide) }

func titleOf(s *presentation.Slide) string {
	for shape := range s.Shapes() {
		if isTitle(shape) {
			return strings.TrimSpace(strings.ReplaceAll(shape.Text(), "\n", " "))
		}
	}
	return ""
}

func isTitle(s *presentation.Shape) bool {
	ph, ok := s.Placeholder()
	return ok && (ph.Type == presentation.PlaceholderTitle || ph.Type == presentation.PlaceholderCenterTitle)
}

func (b *builder) page(page *layout.Canvas) {
	slide, ok := page.Source.(*presentation.Slide)
	if !ok {
		return
	}
	b.slide, b.res, b.lists = slide, b.resolved.Resolve(slide), map[markup.Node]bool{}
	b.themed = b.res.Drawing().Colors(drawing.Color{})
	b.background(page)
	for i, block := range page.Blocks {
		switch src := block.Source.(type) {
		case *smartart.Shape:
			b.diagramShape(src, block)
			continue
		case *presentation.Slide:
			// The background is painted whole above.
			continue
		case *slidelayout.Object:
			if src.Shape.Kind() == presentation.KindDiagram {
				b.startDiagram(src, page.Blocks[i+1:])
				continue
			}
			if len(block.Lines) == 0 && len(block.Fills) == 0 && len(block.Strokes) == 0 {
				b.linked(src.Shape, func() {
					b.p.Figure(b.alternative(src.Shape), func() { b.object(src) })
				})
				continue
			}
			b.linked(src.Shape, func() { b.text(block, src.Shape) })
			continue
		case *slidelayout.Cell:
			if len(block.Lines) == 0 && (len(block.Fills) == 0 || block.Fills[0].Rect == src.Box) {
				fill := src.Style.Fill.Resolve(b.colors())
				s := paint.Shape{Box: src.Box, Fill: fill, Colors: b.colors()}
				if fill.Kind == drawing.PictureFill {
					if _, id := find(src.Cell.Node(), "blip", "embed"); id != "" {
						if part := paint.Related(src.Table.Shape.Surface().Part(), id); part != nil {
							s.FillData, _ = part.Data()
						}
					}
					if s.FillData == nil {
						b.p.Report(paint.PictureMissing)
					}
				}
				b.p.Shape(s)
				// Every cell is in the table, also one without text.
				b.cell(src, func() {})
				continue
			}
			b.cell(src, func() { b.text(block, src.Table.Shape) })
			continue
		}
		b.p.Block(block)
	}
}

// own reports whether the shape is the slide's, not the layout's or master's.
func (b *builder) own(s *presentation.Shape) bool { return s.Surface().Part() == b.slide.Part() }

func (b *builder) alternative(s *presentation.Shape) string {
	if !b.own(s) {
		return ""
	}
	return paint.AlternativeText(s.Node())
}

// address is what a link of the slide leads to, "" for one that is not made.
func (b *builder) address(on presentation.Surface, n markup.Node) string {
	if n.IsZero() {
		return ""
	}
	l := b.pres.ResolveLink(on, n)
	if l.Slide != nil {
		return "#" + anchorName(b.numbers[l.Slide])
	}
	url, ok := b.p.Link(l.URL)
	if !ok || url[0] == '#' {
		return ""
	}
	return url
}

// linked runs paint inside the link of the whole shape, if it has one.
func (b *builder) linked(s *presentation.Shape, paint func()) {
	if l, ok := s.Link(); ok {
		address := ""
		if l.Slide != nil {
			address = "#" + anchorName(b.numbers[l.Slide])
		} else if url, ok := b.p.Link(l.URL); ok && url[0] != '#' {
			address = url
		}
		if address != "" {
			b.p.Tag(onerender.TagData{Role: onerender.TagLink, Link: address}, nil, paint)
			return
		}
	}
	paint()
}

func (b *builder) cell(c *slidelayout.Cell, paint func()) {
	if !b.own(c.Table.Shape) {
		paint()
		return
	}
	row := c.Cell.Node().Parent()
	table := row.Parent()
	// A writer keeps a table as a table only when it has a header cell, and
	// tells one by the role; the element name says which kind a cell is.
	data := onerender.TagData{Role: onerender.TagTH, Element: "td", ColSpan: 1}
	if first, _ := table.Child(nsA, "tblPr").Attr("", "firstRow"); c.Row == 0 && (first == "1" || first == "true") {
		data.Element = "th"
	}
	b.p.Tag(onerender.TagData{Role: onerender.TagTable}, table, func() {
		b.p.Tag(onerender.TagData{Role: onerender.TagTR}, row, func() {
			b.p.Tag(data, c.Cell.Node(), paint)
		})
	})
}

// paragraph is the a:p that a run of a line is from.
func paragraph(r *layout.Run) markup.Node {
	switch n := r.Source.(type) {
	case markup.Node:
		if !n.IsZero() {
			return n.Parent()
		}
	case *layout.MathSource:
		if p, ok := n.Owner.(markup.Node); ok {
			return p
		}
	}
	return markup.Node{}
}

// text paints the block of the text of a shape, each line in its place in the
// structure.
func (b *builder) text(block *layout.Block, s *presentation.Shape) {
	if !b.own(s) || len(block.Lines) == 0 {
		b.p.Block(block)
		return
	}
	shell := *block
	shell.Lines = nil
	fill := shell
	fill.Strokes = nil
	fill.Fills = slices.DeleteFunc(slices.Clone(block.Fills), func(f layout.Fill) bool { return f.Over })
	b.p.Block(&fill)

	title := isTitle(s)
	for _, line := range block.Lines {
		var para markup.Node
		labelled := false
		for i := range line.Runs {
			if para.IsZero() {
				para = paragraph(&line.Runs[i])
			}
			labelled = labelled || line.Runs[i].Kind == layout.LabelRun
		}
		if labelled && !para.IsZero() {
			b.lists[para] = true
		}
		one := shell
		one.Fills, one.Strokes, one.Lines = nil, nil, []*layout.Line{line}
		runs := func() {
			b.lineBlock(&one, s)
		}
		var key any
		if !para.IsZero() {
			key = para
		}
		switch {
		case title:
			b.p.Tag(onerender.TagData{Role: onerender.TagP, Element: "h1"}, s.Node(), runs)
		case b.lists[para]:
			b.p.Tag(onerender.TagData{Role: onerender.TagL}, s.Node(), func() {
				b.p.Tag(onerender.TagData{Role: onerender.TagLI}, key, runs)
			})
		default:
			b.p.Tag(onerender.TagData{Role: onerender.TagP}, key, runs)
		}
	}
	rest := shell
	rest.Fills = slices.DeleteFunc(slices.Clone(block.Fills), func(f layout.Fill) bool { return !f.Over })
	b.p.Block(&rest)
}

// lineBlock paints a block of one line, with its labels and links in their own
// elements.
func (b *builder) lineBlock(block *layout.Block, s *presentation.Shape) {
	b.p.BlockRuns(block, func(r *layout.Run, paint func()) {
		if r.Kind == layout.LabelRun {
			b.p.Tag(onerender.TagData{Role: onerender.TagLbl}, nil, paint)
			return
		}
		if n, ok := r.Source.(markup.Node); ok {
			if link := b.address(s.Surface(), n.Child(nsA, "rPr").Child(nsA, "hlinkClick")); link != "" {
				b.p.Tag(onerender.TagData{Role: onerender.TagLink, Link: link}, link, paint)
				return
			}
		}
		paint()
	})
}

// grids are the columns and rows of a handout page.
var grids = map[int][2]int{1: {1, 1}, 2: {1, 2}, 3: {1, 3}, 4: {2, 2}, 6: {2, 3}, 9: {3, 3}}

// paper is the size of notes and handout pages, portrait Letter when the
// presentation states none.
func (b *builder) paper() (width, height layout.Length) {
	size := b.pres.NotesSize()
	width, height = layout.Length(size.CX)*10, layout.Length(size.CY)*10
	if width < layout.Pt(72) || height < layout.Pt(72) || width > layout.Pt(10000) || height > layout.Pt(10000) {
		return layout.Pt(612), layout.Pt(792)
	}
	return width, height
}

// thumbnail paints a slide inside the box, as large as fits, with a line
// around it.
func (b *builder) thumbnail(page *layout.Canvas, box layout.Rect) {
	if !(page.Width > 0 && page.Height > 0 && box.Width > 0 && box.Height > 0) {
		return
	}
	scale := min(float64(box.Width)/float64(page.Width), float64(box.Height)/float64(page.Height))
	w, h := layout.Length(float64(page.Width)*scale), layout.Length(float64(page.Height)*scale)
	x, y := box.X+(box.Width-w)/2, box.Y+(box.Height-h)/2
	b.p.Scaled(x, y, scale, func() {
		b.p.Clip(layout.Rect{Width: page.Width, Height: page.Height}, func() { b.page(page) })
	})
	edge := layout.Point / 2
	for _, r := range []layout.Rect{{X: x, Y: y, Width: w, Height: edge}, {X: x, Y: y + h - edge, Width: w, Height: edge},
		{X: x, Y: y, Width: edge, Height: h}, {X: x + w - edge, Y: y, Width: edge, Height: h}} {
		b.p.FillRect(r, "000000")
	}
}

func (b *builder) handout(slides []*layout.Canvas, per int) {
	width, height := b.paper()
	b.p.AddPage(width, height)
	margin := min(width, height) / 16
	grid := grids[per]
	w, h := (width-2*margin)/layout.Length(grid[0]), (height-2*margin)/layout.Length(grid[1])
	for i, page := range slides {
		box := layout.Rect{X: margin + layout.Length(i%grid[0])*w, Y: margin + layout.Length(i/grid[0])*h, Width: w, Height: h}
		gap := margin / 4
		box.X, box.Y, box.Width, box.Height = box.X+gap, box.Y+gap, box.Width-2*gap, box.Height-2*gap
		b.thumbnail(page, box)
	}
}

// notes paints a notes page: the slide above, its speaker notes below. Notes
// longer than the page are cut off.
func (b *builder) notes(page *layout.Canvas) {
	width, height := b.paper()
	b.p.AddPage(width, height)
	margin := min(width, height) / 10
	b.thumbnail(page, layout.Rect{X: margin, Y: margin, Width: width - 2*margin, Height: height/2 - margin})
	slide, ok := page.Source.(*presentation.Slide)
	if !ok {
		return
	}
	y := height/2 + margin/2
	style := &layout.Style{Font: "Calibri", Size: layout.Pt(12), Color: "000000"}
	for i, text := range strings.Split(slide.NotesText(), "\n") {
		if y >= height-margin || i > 1000 {
			break
		}
		if text == "" {
			y += style.Size
			continue
		}
		shaped, err := b.setter.Shape(layout.Paragraph{Spans: []layout.Span{{Text: text, Style: style}}})
		if err != nil {
			b.p.Fail(err)
			return
		}
		b.p.Tag(onerender.TagData{Role: onerender.TagP}, nil, func() {
			for at, n := 0, 0; n < 1000; n++ {
				line := shaped.Line(at, width-2*margin)
				if y+line.Height > height-margin {
					y = height
					return
				}
				line.Shift(margin, y)
				y += line.Height
				b.p.Line(&line)
				if line.Last || line.Next <= at {
					return
				}
				at = line.Next
			}
		})
	}
}

func (b *builder) colors() drawing.ColorContext { return b.themed }

func (b *builder) background(page *layout.Canvas) {
	fill, _ := b.res.Background()
	if fill.Kind == drawing.FillUnset || fill.Kind == drawing.NoFill {
		return
	}
	s := paint.Shape{Box: layout.Rect{Width: page.Width, Height: page.Height}, Fill: fill.Resolve(b.colors()), Colors: b.colors()}
	if part := b.res.BackgroundPicture(); part != nil {
		s.FillData, _ = part.Data()
	}
	b.p.Shape(s)
}

const (
	nsP = "http://schemas.openxmlformats.org/presentationml/2006/main"
	nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"
)

// object paints a shape as it looks on the slide, without its text.
func (b *builder) object(obj *slidelayout.Object) {
	s := obj.Shape
	part := s.Surface().Part()
	switch s.Kind() {
	case presentation.KindTable:
		return
	case presentation.KindChart:
		if ref, id := find(s.Node(), "chart", "id"); !ref.IsZero() {
			if c := b.charts(part, id); c != nil {
				b.p.Chart(obj.Box, c)
				return
			}
		}
		b.p.Report(paint.ContentSkipped)
		return
	case presentation.KindOLEObject, presentation.KindGraphicFrame:
		// An embedded object shows the picture that was saved with it.
		if _, id := find(s.Node(), "blip", "embed"); id != "" {
			if pic := paint.PartPicture(paint.Related(part, id), nil); pic != nil {
				b.p.Shape(paint.Shape{Box: obj.Box, Rotation: obj.Rotation, FlipH: obj.FlipH, FlipV: obj.FlipV, Picture: pic})
				return
			}
		}
		b.p.Report(paint.ContentSkipped)
		return
	case presentation.KindContentPart:
		b.p.Report(paint.ContentSkipped)
		return
	}
	look := obj.Look
	shape := paint.Shape{Box: obj.Box, Rotation: obj.Rotation, FlipH: obj.FlipH, FlipV: obj.FlipV,
		Geometry: look.Geometry, Fill: look.Fill, Line: look.Line, Effects: look.Effects, Colors: b.colors()}
	if shape.Fill.Kind == drawing.GroupFill {
		// No group around the shape has a fill.
		shape.Fill = drawing.Fill{Kind: drawing.NoFill}
	} else if shape.Fill.Kind == drawing.PictureFill {
		if img := b.res.FillPicture(s); img != nil {
			shape.FillData, _ = img.Data()
		}
	}
	if blip := s.Node().Child(nsP, "blipFill"); !blip.IsZero() {
		fill := drawing.ParseFill(blip).Resolve(shape.Colors)
		if img := s.Picture(); img != nil {
			shape.Picture = paint.PartPicture(img, fill.Picture)
		} else {
			b.p.Report(paint.PictureMissing)
		}
	}
	b.p.Shape(shape)
}

// find returns the first element below n with the local name and a
// relationship attribute, and the id the attribute holds.
func find(n markup.Node, local, name string) (markup.Node, string) {
	for e := range n.Descendants() {
		if e.LocalName() != local {
			continue
		}
		for _, space := range []string{"http://schemas.openxmlformats.org/officeDocument/2006/relationships",
			"http://purl.oclc.org/ooxml/officeDocument/relationships"} {
			if id, ok := e.Attr(space, name); ok {
				return e, id
			}
		}
	}
	return markup.Node{}, ""
}

func finish(p *paint.Painter) (*render.Result, error) {
	b, err := p.Finish()
	if err != nil {
		return nil, err
	}
	return paint.Wrap(b).(*render.Result), nil
}
