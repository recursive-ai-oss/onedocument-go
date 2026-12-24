// Package sheets paints a workbook as it prints.
//
// Writing the first page as PNG. A Result also writes PDF, SVG and other
// pictures; package render has the options. The values painted are those the
// file holds, stale or not: Recalculate first if they may be. A formula without
// a stored value shows its calculated result, as
// [spreadsheet.Workbook.SetDisplayCalculation] says.
//
//	m, err := spreadsheet.OpenFile("book.xlsx")
//	if err != nil {
//		return err
//	}
//	defer m.Close()
//	result, err := sheets.Paint(m)
//	if err != nil {
//		return err
//	}
//	if err := result.WritePNG(os.Stdout, 0, 96); err != nil {
//		return err
//	}
package sheets

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
	sheetlayout "recursiveai.org/go/onedocument/layout/sheets"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Paint paints the printed pages of the visible worksheets of w, on their own
// paper and margins as layout/sheets places them, with the pictures, shapes
// and charts on them. [render.WithHidden] prints hidden sheets too. A workbook
// with nothing to print gives one blank Letter page. Conditional formats and
// table styles are applied, and the pictures of headers and footers painted.
//
// In the structure of the document each sheet is a table of rows and cells; a
// table's header row holds header cells. Headers, footers, gridlines and
// repeated titles are decoration. The workbook is not changed, and must not be
// while Paint runs. It fails with [diag.ErrUnsupported] when there is text and
// no font to draw it with.
//
// [diag.ErrUnsupported]: recursiveai.org/go/onedocument/diag.ErrUnsupported
func Paint(w *spreadsheet.Workbook, options ...render.Option) (*render.Result, error) {
	return PaintContext(context.Background(), w, options...)
}

// PaintContext is [Paint], stopping with the context's error when the context
// ends.
func PaintContext(ctx context.Context, w *spreadsheet.Workbook, options ...render.Option) (*render.Result, error) {
	if w == nil {
		return nil, errors.New("sheets: nil workbook")
	}
	c, err := paint.NewConfig(options)
	if err != nil {
		return nil, err
	}
	settings := []sheetlayout.Option{sheetlayout.WithFonts(c.Fonts), sheetlayout.WithMaxPages(c.MaxPages),
		sheetlayout.WithTime(c.Time), sheetlayout.WithSheets(c.Sheets...), sheetlayout.WithFileName(c.FileName),
		sheetlayout.WithDisplayScale(c.DisplayScale)}
	if c.Hidden {
		settings = append(settings, sheetlayout.WithHiddenSheets())
	}
	laid, err := sheetlayout.LayoutContext(ctx, w, settings...)
	if err != nil {
		return nil, err
	}
	b := &builder{p: paint.NewPainter(ctx, c), config: c, sheets: map[*spreadsheet.Sheet]*sheet{},
		boxes:   map[glyphKey]glyphBox{},
		objects: paint.Objects{Drawing: w.DrawingResolver(), Charts: paint.Charts(w.Package()), Package: w.Package()}}
	b.p.ReportLayout(laid.Notes, laid.Substitutions)
	title, language := "", ""
	if props, err := w.Properties(); err == nil {
		title, _ = props.Get(docprops.Title)
		language, _ = props.Get(docprops.Language)
	}
	b.p.Describe(title, language)
	// Every sheet is known before the first page, so that a link may lead
	// forward.
	for _, page := range laid.Pages {
		if source, ok := page.Source.(*sheetlayout.Page); ok {
			b.sheet(source.Sheet)
		}
	}
	b.findTargets()
	for i, page := range laid.Pages {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.page(i, page)
	}
	if len(laid.Pages) == 0 {
		b.p.AddPage(layout.Pt(612), layout.Pt(792))
	}
	return finish(b.p)
}

type builder struct {
	p       *paint.Painter
	config  paint.Config
	objects paint.Objects
	sheets  map[*spreadsheet.Sheet]*sheet
	// targets are the places links lead to, which alone need a name.
	targets map[string]bool
	boxes   map[glyphKey]glyphBox
}

// sheet is what painting knows of one sheet.
type sheet struct {
	index  int
	links  []spreadsheet.Hyperlink
	tables []*spreadsheet.Table
	// painted is the page on which each cell was first put in the structure.
	painted map[spreadsheet.Ref]int
	started bool
}

func (b *builder) sheet(s *spreadsheet.Sheet) *sheet {
	info := b.sheets[s]
	if info == nil {
		info = &sheet{index: len(b.sheets) + 1, links: s.Hyperlinks(), tables: s.Tables(), painted: map[spreadsheet.Ref]int{}}
		// Every cell looks through the links.
		if len(info.links) > maxLinks {
			info.links = info.links[:maxLinks]
		}
		b.sheets[s] = info
	}
	return info
}

const maxLinks = 2000

func contains(r spreadsheet.Range, c spreadsheet.Ref) bool {
	return c.Row >= r.From.Row && c.Row <= r.To.Row && c.Column >= r.From.Column && c.Column <= r.To.Column
}

func (s *sheet) header(c spreadsheet.Ref) bool {
	for _, t := range s.tables {
		if r := t.Range(); contains(r, c) && c.Row < r.From.Row+t.HeaderRows() {
			return true
		}
	}
	return false
}

// findTargets collects the places that the links of the painted sheets lead
// to.
func (b *builder) findTargets() {
	for s, info := range b.sheets {
		for _, l := range info.links {
			if l.URL != "" {
				continue
			}
			if name, ok := b.target(s, l.Location); ok {
				if b.targets == nil {
					b.targets = map[string]bool{}
				}
				b.targets[name] = true
			}
		}
	}
}

// target is the name of the place a link to location leads to, such as
// "'Sheet 2'!A1", and false when it is no cell of a sheet that is painted.
func (b *builder) target(from *spreadsheet.Sheet, location string) (string, bool) {
	on, cell := from, location
	if i := strings.LastIndexByte(location, '!'); i >= 0 {
		name := location[:i]
		if len(name) > 1 && name[0] == '\'' && name[len(name)-1] == '\'' {
			name = strings.ReplaceAll(name[1:len(name)-1], "''", "'")
		}
		on, cell = nil, location[i+1:]
		for s := range b.sheets {
			if strings.EqualFold(s.Name(), name) {
				on = s
			}
		}
	}
	first, _, _ := strings.Cut(cell, ":")
	r, err := spreadsheet.ParseRange(strings.ReplaceAll(first, "$", ""))
	if on == nil || err != nil {
		return "", false
	}
	return b.anchor(b.sheet(on), r.From), true
}

func (b *builder) anchor(s *sheet, c spreadsheet.Ref) string {
	return strconv.Itoa(s.index) + "." + strconv.Itoa(c.Row) + "." + strconv.Itoa(c.Column)
}

// linked is the address the cell leads to, "" when it has none.
func (b *builder) linked(s *spreadsheet.Sheet, info *sheet, c spreadsheet.Ref) string {
	for _, l := range info.links {
		if !contains(l.Range, c) {
			continue
		}
		if l.URL == "" {
			if name, ok := b.target(s, l.Location); ok {
				return "#" + name
			}
			return ""
		}
		url := l.URL
		if l.Location != "" {
			url += "#" + l.Location
		}
		url, ok := b.p.Link(url)
		if !ok || url[0] == '#' {
			return ""
		}
		return url
	}
	return ""
}

type rowKey struct {
	sheet *spreadsheet.Sheet
	row   int
}

func (b *builder) page(number int, page *layout.Canvas) {
	b.p.AddPage(page.Width, page.Height)
	b.p.ReserveBlocks(page.Blocks)
	if source, ok := page.Source.(*sheetlayout.Page); ok {
		if info := b.sheet(source.Sheet); !info.started {
			info.started = true
			b.p.Heading(1, source.Sheet.Name(), 0)
		}
	}
	for i := 0; i < len(page.Blocks); i++ {
		block := page.Blocks[i]
		switch src := block.Source.(type) {
		case *sheetlayout.Cell:
			if len(block.Lines) > 0 {
				i += b.cells(number, page.Blocks[i:]) - 1
				continue
			}
		case *sheetlayout.Icon:
			draw := func() { b.p.Icon(src.Icon.Set, src.Icon.Index, src.Box) }
			if block.Clip != nil {
				b.p.Clip(*block.Clip, draw)
			} else {
				draw()
			}
			continue
		case *sheetlayout.DataBar:
			if src.Bar.Gradient && len(block.Fills) > 0 {
				b.gradientBar(block, src)
				continue
			}
		case *sheetlayout.Shading:
			b.shading(block, src)
			continue
		case *sheetlayout.HeaderPicture:
			// Headers and footers are decoration: no element is opened.
			b.p.VML(&paint.Objects{Part: src.Part}, src.Shape, src.Box)
			continue
		case *sheetlayout.Object:
			b.object(number, src, block.Clip)
			continue
		}
		b.p.Block(block)
	}
}

// object paints a drawing object, unless it is left out, and then what the
// options put where it is, all inside clip but the text of shapes, which has
// its own area.
func (b *builder) object(page int, src *sheetlayout.Object, clip *layout.Rect) {
	if !b.config.NoDrawings {
		objects := b.objects
		objects.Part = src.Drawing
		objects.Clip, objects.TextArea, objects.Scale = clip, &src.Area, src.Scale
		b.p.SheetObject(&objects, drawing.SheetObject(src.Anchor), src.Box)
	}
	rest := func() { b.painted(page, src) }
	if clip != nil {
		b.p.Clip(*clip, rest)
	} else {
		rest()
	}
}

// painted paints what the options put where an object is.
func (b *builder) painted(page int, src *sheetlayout.Object) {
	if b.config.ObjectPainter != nil {
		b.config.ObjectPainter(paint.SheetObject{Sheet: src.Sheet.Name(), Page: page, Anchor: src.Anchor,
			Box: src.Box, List: b.p.List(), NewID: b.p.NewID})
	}
	if b.config.ObjectPlaceholders {
		r, grey := src.Box, "808080"
		edge := func(x1, y1, x2, y2 layout.Length) layout.Stroke {
			return layout.Stroke{X1: x1, Y1: y1, X2: x2, Y2: y2, Width: layout.Point / 2, Color: grey}
		}
		b.p.Block(&layout.Block{Strokes: []layout.Stroke{
			edge(r.X, r.Y, r.X+r.Width, r.Y), edge(r.X+r.Width, r.Y, r.X+r.Width, r.Y+r.Height),
			edge(r.X+r.Width, r.Y+r.Height, r.X, r.Y+r.Height), edge(r.X, r.Y+r.Height, r.X, r.Y),
		}})
	}
}

// cells paints the text of the cells that the blocks start with and returns how
// many blocks it took, at least one. A cell goes in its place in the structure
// the first time it is printed; cells that follow each other share the element
// of their table and of their row.
func (b *builder) cells(number int, blocks []*layout.Block) int {
	source := blocks[0].Source.(*sheetlayout.Cell)
	info := b.sheet(source.Sheet)
	if first, ok := info.painted[source.Ref]; ok && first != number {
		b.text(blocks[0])
		return 1
	}
	// The cells of one table element: of one sheet and none printed before,
	// which is decoration and stays outside.
	type cell struct {
		block  *layout.Block
		source *sheetlayout.Cell
	}
	run := []cell{{blocks[0], source}}
	for _, block := range blocks[1:] {
		next, ok := block.Source.(*sheetlayout.Cell)
		if !ok || len(block.Lines) == 0 || next.Sheet != source.Sheet {
			break
		}
		if first, ok := info.painted[next.Ref]; ok && first != number {
			break
		}
		run = append(run, cell{block, next})
	}
	b.p.Tag(onerender.TagData{Role: onerender.TagTable}, source.Sheet, func() {
		for i := 0; i < len(run); {
			row := run[i].source.Ref.Row
			b.p.Tag(onerender.TagData{Role: onerender.TagTR}, rowKey{source.Sheet, row}, func() {
				for ; i < len(run) && run[i].source.Ref.Row == row; i++ {
					b.cell(number, info, run[i].block, run[i].source)
				}
			})
		}
	})
	return len(run)
}

// cell paints the text of a cell in its element of the row.
func (b *builder) cell(number int, info *sheet, block *layout.Block, source *sheetlayout.Cell) {
	info.painted[source.Ref] = number
	if b.targets != nil {
		if name := b.anchor(info, source.Ref); b.targets[name] {
			b.p.Anchor(name, block.Lines[0].Top)
		}
	}
	// A writer keeps a table as a table only when it has a header cell, and
	// tells one by the role; the element name says which kind a cell is.
	tag := onerender.TagData{Role: onerender.TagTH, Element: "td"}
	if info.header(source.Ref) {
		tag.Element = "th"
	}
	b.p.Tag(tag, *source, func() {
		if link := b.linked(source.Sheet, info, source.Ref); link != "" {
			b.p.Tag(onerender.TagData{Role: onerender.TagLink, Link: link}, nil, func() { b.text(block) })
			return
		}
		b.text(block)
	})
}

func finish(p *paint.Painter) (*render.Result, error) {
	b, err := p.Finish()
	if err != nil {
		return nil, err
	}
	return paint.Wrap(b).(*render.Result), nil
}
