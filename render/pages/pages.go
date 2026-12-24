// Package pages paints the pages of a Word document.
//
// Writing the first page as PNG. A Result also writes PDF, SVG and other
// pictures; package render has the options.
//
//	m, err := document.OpenFile("report.docx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	result, err := pages.Paint(m)
//	if err != nil {
//		return err
//	}
//	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
//		return err
//	}
package pages

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/embedfonts/docfonts"
	"recursiveai.org/go/onedocument/internal/pagesink"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/internal/rtfread"
	"recursiveai.org/go/onedocument/layout"
	layoutpages "recursiveai.org/go/onedocument/layout/pages"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/render"
)

// Paint lays out d and paints its pages: text, tables, headers, footers, notes,
// pictures, shapes, charts and the page colour. In the structure of the
// document headings, paragraphs, lists, tables, links and described pictures
// are what they are; headers and footers are decoration. The headings make
// the outline. The document is not changed, and must not be while Paint runs.
// It fails with [diag.ErrUnsupported] when there is text and no font to draw
// it with.
//
// [diag.ErrUnsupported]: recursiveai.org/go/onedocument/diag.ErrUnsupported
func Paint(d *document.Document, options ...render.Option) (*render.Result, error) {
	return PaintContext(context.Background(), d, options...)
}

// PaintContext is [Paint], stopping with the context's error when the context
// ends.
func PaintContext(ctx context.Context, d *document.Document, options ...render.Option) (*render.Result, error) {
	if d == nil {
		return nil, errors.New("pages: nil document")
	}
	return paintDocument(ctx, d, options)
}

func paintDocument(ctx context.Context, d *document.Document, options []render.Option) (*render.Result, error) {
	c, err := paint.NewConfig(options)
	if err != nil {
		return nil, err
	}
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	// The fonts the document embeds draw its charts and diagrams too.
	refused := false
	if !c.NoEmbeddedFonts {
		c.Fonts, refused = docfonts.Prefer(d, c.Fonts)
	}
	parts := map[*markup.Document]*opc.Part{}
	for _, s := range stories {
		parts[s.Node().Document()] = s.Part()
	}
	background := ""
	if len(stories) > 0 {
		for n := range stories[0].Node().Document().Root().Elements() {
			if n.LocalName() == "background" {
				background, _ = n.Attr(n.NamespaceURI(), "color")
			}
		}
	}
	_, defaults := d.Styles().Defaults()
	language := defaults.Language.Or("")
	title := ""
	if props, err := d.Properties(); err == nil {
		title, _ = props.Get(docprops.Title)
		if language == "" {
			language, _ = props.Get(docprops.Language)
		}
	}
	// Word reads a document that states no language as United States English.
	language = cmp.Or(language, "en-US")
	bookmarks, err := d.Bookmarks()
	if err != nil {
		return nil, err
	}
	marks := map[markup.Node][]string{}
	for _, m := range bookmarks {
		if from, _, ok := m.Range(); ok {
			n := from.Paragraph.Node()
			marks[n] = append(marks[n], m.Name)
		}
	}
	var b *builder
	// start begins the painting, again when layout takes back what it gave.
	start := func() {
		b = &builder{p: paint.NewPainter(ctx, c), parts: parts, language: language, bookmarks: marks,
			objects: paint.Objects{Drawing: d.DrawingResolver(), Charts: paint.Charts(d.Package()), Package: d.Package()},
			links:   map[markup.Node]map[markup.Node]string{}, headings: map[markup.Node]bool{},
			headers: map[markup.Node][]bool{}, rows: map[cellKey]int{}, anchored: map[markup.Node]bool{}}
		b.p.Describe(title, language)
		if refused {
			b.p.Report(paint.EmbeddedFontRefused)
		}
	}
	start()
	// Pages are taken from layout one by one when they are written one by one.
	layoutContext := ctx
	if pagesink.PDFFrom(ctx) != nil {
		layoutContext = pagesink.WithLayout(ctx, &pagesink.Layout{Page: func(page, inlineText any) {
			b.inlineText, _ = inlineText.(map[markup.Node]*layoutpages.Float)
			b.page(page.(*layoutpages.Page), background)
		}, Reset: start})
	}
	layoutOptions := []layoutpages.Option{layoutpages.WithFonts(c.Fonts), layoutpages.WithMaxPages(c.MaxPages), layoutpages.WithTime(c.Time), layoutpages.WithFileName(c.FileName),
		// The fonts of the document are in the set already, or are not wanted.
		layoutpages.WithoutEmbeddedFonts()}
	if c.UpdateFields {
		layoutOptions = append(layoutOptions, layoutpages.WithUpdatedFields())
	}
	laid, err := layoutpages.LayoutContext(layoutContext, d, layoutOptions...)
	if err != nil {
		return nil, err
	}
	b.inlineText = laid.InlineText
	b.p.ReportLayout(laid.Notes, laid.Substitutions)
	// A streamed page has been painted, and is empty.
	for _, page := range laid.Pages[b.painted:] {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.page(page, background)
	}
	return finish(b.p)
}

type builder struct {
	p *paint.Painter
	// inlineText is that of the layout; painted counts the pages painted.
	inlineText map[markup.Node]*layoutpages.Float
	painted    int
	objects    paint.Objects
	parts      map[*markup.Document]*opc.Part
	// drawn counts the objects painted of each run of the page, which tells
	// the next one.
	drawn    map[markup.Node]int
	language string

	bookmarks map[markup.Node][]string
	// anchored are the paragraphs whose bookmarks have their place.
	anchored map[markup.Node]bool
	// links are the addresses of the runs of each paragraph seen.
	links    map[markup.Node]map[markup.Node]string
	headings map[markup.Node]bool
	// headers says of each table which rows are header rows.
	headers map[markup.Node][]bool
	rows    map[cellKey]int

	// list numbers the lists of the body: a paragraph that is no list item
	// ends the one before it.
	list, lists int
	open        []item
	// turn is that of the text box whose lines are painted.
	turn layout.Turn
}

// item is a list item that deeper ones are nested in.
type item struct {
	level int
	node  markup.Node
}

type listKey struct {
	list, level int
}

type cellKey struct {
	table       markup.Node
	row, column int
}

// on is the objects of the part that n is in.
func (b *builder) on(n markup.Node) *paint.Objects {
	o := b.objects
	o.Part = b.parts[n.Document()]
	return &o
}

func (b *builder) page(page *layoutpages.Page, background string) {
	b.painted++
	b.p.AddPage(page.Width, page.Height)
	b.p.ReserveLines(page.Header, page.Footer, page.Body, page.Footnotes)
	if len(background) == 6 {
		b.p.FillRect(layout.Rect{Width: page.Width, Height: page.Height}, background)
	}
	b.drawn = map[markup.Node]int{}
	floats := slices.Clone(page.Floats)
	slices.SortStableFunc(floats, func(x, y *layoutpages.Float) int { return cmp.Compare(x.ZOrder, y.ZOrder) })
	for _, f := range floats {
		if f.Behind {
			b.float(f)
		}
	}
	b.p.Fills(page.Fills, false)
	for _, d := range page.Decorations {
		if d.Line != nil {
			b.p.Line(d.Line)
		} else if d.Width > 0 && d.Height > 0 {
			b.p.FillRect(d.Rect, "000000")
		}
	}
	// Headers and footers are no part of the structure.
	for _, l := range page.Header {
		b.line(l, false)
	}
	for _, l := range page.Footer {
		b.line(l, false)
	}
	b.tables(page.HeaderTables, nil)
	b.tables(page.FooterTables, nil)

	// The body is painted in the order it reads, which is that of the
	// structure: each table before the first line that follows it.
	tables := page.Tables
	for _, l := range page.Body {
		for len(tables) > 0 && before(tables[0], l) {
			b.tables(tables[:1], b.inStructure())
			tables = tables[1:]
		}
		b.line(l, true)
	}
	b.tables(tables, b.inStructure())
	for _, l := range page.Footnotes {
		b.line(l, true)
	}
	for _, l := range page.Endnotes {
		b.line(l, true)
	}
	b.tables(page.NoteTables, b.inStructure())
	b.p.Fills(page.Fills, true)
	for _, f := range floats {
		if !f.Behind {
			b.float(f)
		}
	}
}

// before reports whether the table comes before the line: it starts higher, in
// the columns the line is in or left of it.
func before(t *layoutpages.Table, l *layout.Line) bool {
	if t.X+t.Width <= l.Left {
		return true
	}
	return t.X < l.Left+l.Width && t.Y <= l.Top
}

// cell is the place of the structure the content of a cell goes into.
type cell func(paint func())

// inStructure says that tables are part of the structure.
func (b *builder) inStructure() cell { return func(paint func()) { paint() } }

func (b *builder) tables(tables []*layoutpages.Table, within cell) {
	for _, t := range tables {
		node := t.Table.Node()
		headers, ok := b.headers[node]
		if !ok && !node.IsZero() {
			for row := range t.Table.Rows() {
				header, _ := row.Direct().Header.Get()
				headers = append(headers, header)
			}
			b.headers[node] = headers
		}
		for _, row := range t.Rows {
			for _, c := range row.Cells {
				content := func(wrap cell) {
					for _, l := range c.Lines {
						b.line(l, wrap != nil)
					}
					b.tables(c.Tables, wrap)
				}
				// A header row printed again is decoration.
				if within == nil || row.Repeated {
					content(nil)
					continue
				}
				// A writer keeps a table as a table only when it has a header
				// cell, and tells one by the role; the element name says
				// which kind a cell is.
				data := onerender.TagData{Role: onerender.TagTH, Element: "td", ColSpan: c.ColumnSpan, RowSpan: c.RowSpan}
				if row.Index >= 0 && row.Index < len(headers) && headers[row.Index] {
					data.Element = "th"
				}
				within(func() {
					b.p.Tag(onerender.TagData{Role: onerender.TagTable}, node, func() {
						b.p.Tag(onerender.TagData{Role: onerender.TagTR}, cellKey{node, row.Index, -1}, func() {
							key := cellKey{node, row.Index, c.Column}
							b.p.Tag(data, key, func() {
								content(func(paint func()) { b.p.Tag(data, key, paint) })
							})
						})
					})
				})
			}
		}
	}
}

func (b *builder) float(f *layoutpages.Float) {
	if !f.Node.IsZero() {
		if f.Node.LocalName() == "anchor" {
			b.p.Graphic(b.on(f.Node), f.Node, f.Rect)
		} else {
			b.p.VML(b.on(f.Node), f.Node, f.Rect)
		}
	}
	b.turned(f.Turn, func() {
		b.p.Fills(f.Fills, false)
		for _, l := range f.Lines {
			b.line(l, true)
		}
		b.tables(f.Tables, b.inStructure())
		b.p.Fills(f.Fills, true)
	})
}

// turned paints the text of a text box, turned as it is.
func (b *builder) turned(t layout.Turn, paint func()) {
	outer := b.turn
	if t.Angle != 0 {
		b.turn = t
	}
	b.p.Turned(t, paint)
	b.turn = outer
}

// top is the height on the page of the start of a line.
func (b *builder) top(l *layout.Line) layout.Length {
	_, y := b.turn.Apply(l.Left, l.Top)
	if b.turn.Angle == 0 {
		return l.Top
	}
	return y
}

// line paints the text of a line, in the structure when it is content, and the
// objects set in it.
func (b *builder) line(l *layout.Line, content bool) {
	para, _ := l.Source.(document.Paragraph)
	node := para.Node()
	// The first line of a paragraph places its bookmarks. A long paragraph may
	// hold many, too many to go through again for each of its lines.
	if names := b.bookmarks[node]; len(names) > 0 && !b.anchored[node] {
		b.anchored[node] = true
		for _, name := range names {
			b.p.Anchor(name, b.top(l))
		}
	}
	if content && !node.IsZero() {
		b.structured(l, para, node)
	} else {
		b.p.Line(l)
	}
	for i := range l.Runs {
		r := &l.Runs[i]
		run, ok := r.Source.(document.Run)
		if r.Kind != layout.ObjectRun || !ok {
			continue
		}
		b.object(l, r, run, content)
	}
}

// structured paints the text of a line in the elements of its paragraph.
func (b *builder) structured(l *layout.Line, para document.Paragraph, node markup.Node) {
	links, ok := b.links[node]
	if !ok {
		links = b.paragraphLinks(node)
		b.links[node] = links
	}
	runs := func() {
		b.p.LineRuns(l, func(r *layout.Run, paint func()) {
			if r.Kind == layout.LabelRun {
				b.p.Tag(onerender.TagData{Role: onerender.TagLbl}, node, paint)
				return
			}
			if r.Style != nil && r.Style.Language != "" && !strings.EqualFold(r.Style.Language, b.language) {
				inner := paint
				paint = func() {
					b.p.Tag(onerender.TagData{Role: onerender.TagSpan, Lang: r.Style.Language}, nil, inner)
				}
			}
			if run, ok := r.Source.(document.Run); ok {
				if link := links[run.Node()]; link != "" {
					b.p.Tag(onerender.TagData{Role: onerender.TagLink, Link: link}, linkKey{node, link}, paint)
					return
				}
			}
			paint()
		})
	}

	if label, ok := para.ListLabel(); ok {
		if len(b.open) == 0 {
			b.lists++
			b.list = b.lists
		}
		for len(b.open) > 0 && b.open[len(b.open)-1].level >= label.Level {
			b.open = b.open[:len(b.open)-1]
		}
		outer := slices.Clone(b.open)
		b.open = append(b.open, item{label.Level, node})
		b.nest(outer, 0, func() {
			b.p.Tag(onerender.TagData{Role: onerender.TagL}, listKey{b.list, label.Level}, func() {
				b.p.Tag(onerender.TagData{Role: onerender.TagLI}, node, runs)
			})
		})
		return
	}
	b.open = b.open[:0]
	if level := para.Format().OutlineLevel; level >= 0 && level < 9 {
		if !b.headings[node] {
			b.headings[node] = true
			b.p.Heading(level+1, para.Text(), b.top(l))
		}
		b.p.Tag(onerender.TagData{Role: onerender.TagP, Element: "h" + string(rune('1'+min(level, 5)))}, node, runs)
		return
	}
	b.p.Tag(onerender.TagData{Role: onerender.TagP}, node, runs)
}

type linkKey struct {
	paragraph markup.Node
	address   string
}

// nest runs paint inside the lists and items it is nested in.
func (b *builder) nest(outer []item, at int, paint func()) {
	if at == len(outer) || at >= 9 {
		paint()
		return
	}
	b.p.Tag(onerender.TagData{Role: onerender.TagL}, listKey{b.list, outer[at].level}, func() {
		b.p.Tag(onerender.TagData{Role: onerender.TagLI}, outer[at].node, func() { b.nest(outer, at+1, paint) })
	})
}

// paragraphLinks maps the runs of a paragraph to the addresses they lead to:
// those inside a w:hyperlink and those of HYPERLINK fields (ECMA-376 Part 1,
// 17.16.22 and 17.16.5.25).
func (b *builder) paragraphLinks(paragraph markup.Node) map[markup.Node]string {
	out := map[markup.Node]string{}
	type field struct {
		instruction strings.Builder
		address     string
	}
	var fields []*field
	address := func(target, anchor string) string {
		if target == "" {
			if anchor == "" {
				return ""
			}
			return "#" + anchor
		}
		if anchor != "" {
			target += "#" + anchor
		}
		url, ok := b.p.Link(target)
		if !ok || url[0] == '#' {
			return ""
		}
		return url
	}
	fieldAddress := func(instruction string) string {
		target, anchor, ok := rtfread.Hyperlink(instruction)
		if !ok {
			return ""
		}
		return address(target, anchor)
	}
	var walk func(n markup.Node, link string, depth int)
	walk = func(n markup.Node, link string, depth int) {
		if depth > 32 {
			return
		}
		for c := range n.Elements() {
			switch c.LocalName() {
			case "hyperlink":
				anchor, _ := c.Attr(c.NamespaceURI(), "anchor")
				target := ""
				if part := b.parts[c.Document()]; part != nil {
					if id := relationship(c); id != "" {
						if rels, err := part.Relationships(); err == nil {
							if rel, ok := rels.ByID(id); ok && rel.External {
								target = rel.Target
							}
						}
						// A link whose address cannot be found leads nowhere.
						if target == "" {
							anchor = ""
						}
					}
				}
				walk(c, address(target, anchor), depth+1)
			case "fldSimple":
				instruction, _ := c.Attr(c.NamespaceURI(), "instr")
				walk(c, cmp.Or(fieldAddress(instruction), link), depth+1)
			case "r":
				for part := range c.Elements() {
					switch part.LocalName() {
					case "fldChar":
						switch kind, _ := part.Attr(part.NamespaceURI(), "fldCharType"); kind {
						case "begin":
							if len(fields) < 32 {
								fields = append(fields, &field{})
							}
						case "separate":
							if len(fields) > 0 {
								f := fields[len(fields)-1]
								f.address = fieldAddress(f.instruction.String())
							}
						case "end":
							if len(fields) > 0 {
								fields = fields[:len(fields)-1]
							}
						}
					case "instrText":
						if n := len(fields); n > 0 && fields[n-1].instruction.Len() < 8192 {
							fields[n-1].instruction.WriteString(part.Text())
						}
					}
				}
				to := link
				for _, f := range fields {
					to = cmp.Or(f.address, to)
				}
				if to != "" {
					out[c] = to
				}
			default:
				walk(c, link, depth+1)
			}
		}
	}
	walk(paragraph, "", 0)
	return out
}

func relationship(n markup.Node) string {
	for _, space := range []string{"http://schemas.openxmlformats.org/officeDocument/2006/relationships",
		"http://purl.oclc.org/ooxml/officeDocument/relationships"} {
		if id, ok := n.Attr(space, "id"); ok {
			return id
		}
	}
	return ""
}

// object paints the next object set in a run.
func (b *builder) object(l *layout.Line, r *layout.Run, run document.Run, content bool) {
	next := b.drawn[run.Node()]
	b.drawn[run.Node()] = next + 1
	for item := range run.Items() {
		switch item.Kind {
		case document.DrawingItem:
			g, ok := item.Drawing()
			// A floating box set in the line has its text there.
			if !ok || g.Floating && b.inlineText[g.Node()] == nil {
				continue
			}
			if next--; next < 0 {
				height := layout.Length(max(0, min(g.Height, 1<<36))) * 10
				box := layout.Rect{X: r.X, Y: l.Baseline - r.Raise - height, Width: r.Width, Height: height}
				if g.Node().LocalName() == "inline" || g.Floating {
					b.p.Graphic(b.on(g.Node()), g.Node(), box)
					b.boxText(g.Node(), box, content)
				}
			}
		case document.VMLItem:
			var shapes []markup.Node
			for shape := range item.Node().Elements() {
				style, _ := shape.Attr("", "style")
				if shape.LocalName() == "shapetype" || shape.LocalName() == "OLEObject" ||
					strings.Contains(strings.ReplaceAll(style, " ", ""), "position:absolute") && b.inlineText[shape] == nil {
					continue
				}
				shapes = append(shapes, shape)
			}
			if len(shapes) == 0 {
				continue
			}
			if next--; next < 0 {
				// The shapes of one w:pict stand side by side.
				x := r.X
				for _, shape := range shapes {
					box := layout.Rect{X: x, Y: l.Top, Width: r.Width, Height: l.Baseline - r.Raise - l.Top}
					if text := b.inlineText[shape]; text != nil && len(shapes) > 1 {
						box.Width = text.Width
					}
					b.p.VML(b.on(shape), shape, box)
					b.boxText(shape, box, content)
					x += box.Width
				}
			}
		}
		if next < 0 {
			break
		}
	}
}

// boxText paints the text of an inline text box at its place, in the structure
// when the line it is set in is content.
func (b *builder) boxText(drawing markup.Node, at layout.Rect, content bool) {
	text := b.inlineText[drawing]
	if text == nil {
		return
	}
	// The layout is read by every page: what is moved is a copy.
	fills := slices.Clone(text.Fills)
	for i := range fills {
		fills[i].X += at.X
		fills[i].Y += at.Y
	}
	turn := text.Turn
	turn.X += at.X
	turn.Y += at.Y
	// The lists of the box are its own: those around it go on after it.
	list, open := b.list, b.open
	b.open = nil
	b.turned(turn, func() {
		b.p.Fills(fills, false)
		for _, l := range text.Lines {
			b.line(moved(l, at.X, at.Y), content)
		}
		var within cell
		if content {
			within = b.inStructure()
		}
		b.tables(movedTables(text.Tables, at.X, at.Y), within)
		b.p.Fills(fills, true)
	})
	b.list, b.open = list, open
}

func moved(l *layout.Line, x, y layout.Length) *layout.Line {
	c := l.Clone()
	c.Shift(x, y)
	return c
}

func movedTables(tables []*layoutpages.Table, x, y layout.Length) []*layoutpages.Table {
	out := make([]*layoutpages.Table, len(tables))
	for i, t := range tables {
		table := *t
		table.X += x
		table.Y += y
		table.Rows = make([]*layoutpages.Row, len(t.Rows))
		for j, r := range t.Rows {
			row := *r
			row.X += x
			row.Y += y
			row.Cells = make([]*layoutpages.Cell, len(r.Cells))
			for k, c := range r.Cells {
				cell := *c
				cell.X += x
				cell.Y += y
				cell.Lines = make([]*layout.Line, len(c.Lines))
				for n, l := range c.Lines {
					cell.Lines[n] = moved(l, x, y)
				}
				cell.Tables = movedTables(c.Tables, x, y)
				row.Cells[k] = &cell
			}
			table.Rows[j] = &row
		}
		out[i] = &table
	}
	return out
}

func finish(p *paint.Painter) (*render.Result, error) {
	b, err := p.Finish()
	if err != nil {
		return nil, err
	}
	return paint.Wrap(b).(*render.Result), nil
}
