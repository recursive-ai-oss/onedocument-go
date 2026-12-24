package sheets

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const (
	nsVML      = "urn:schemas-microsoft-com:vml"
	nsVMLExcel = "urn:schemas-microsoft-com:office:excel"
)

// Note is the Source of the blocks of a printed comment: its box and text
// where it is shown, or its text on the pages after the sheet.
type Note struct {
	Sheet *spreadsheet.Sheet
	Ref   spreadsheet.Ref
}

const (
	// maxRemarks bounds the comments of one sheet that are printed, and
	// maxRemark the bytes of each.
	maxRemarks = 10_000
	maxRemark  = 32_767
)

type remark struct {
	ref  spreadsheet.Ref
	text string
}

// vml reads the legacy drawing that the element of the sheet's root with this
// name refers to (ECMA-376 Part 4, clause 19), nil when there is none that can
// be read.
func (b *builder) vml(p *plan, root markup.Node, name string) (*markup.Document, *vmlPart) {
	ref := root.Child(nsMain, name)
	if ref.IsZero() || p.s.Part() == nil {
		return nil, nil
	}
	id, _ := ref.Attr(nsRelationships, "id")
	rels, err := p.s.Part().Relationships()
	if err != nil {
		return nil, nil
	}
	rel, ok := rels.ByID(id)
	if !ok || rel.External {
		return nil, nil
	}
	part := rels.Part(rel)
	if part == nil {
		return nil, nil
	}
	data, err := part.Data()
	if err != nil {
		return nil, nil
	}
	doc, err := markup.Parse(data)
	if err != nil {
		b.note("layout.drawing")
		return nil, nil
	}
	return doc, &vmlPart{part}
}

// readNotes places the comments that are shown on the sheet: those whose shape
// is visible, at the cells and pixels of its anchor (ECMA-376 Part 4,
// 19.4.2.3).
func (b *builder) readNotes(p *plan) error {
	doc, _ := b.vml(p, p.s.Node(), "legacyDrawing")
	if doc == nil {
		return nil
	}
	texts := map[spreadsheet.Ref]string{}
	for _, c := range p.s.Comments() {
		texts[c.Ref] = c.Text
	}
	shown := 0
	for shape := range doc.Root().Elements() {
		if !shape.Is(nsVML, "shape") {
			continue
		}
		data := shape.Child(nsVMLExcel, "ClientData")
		style, _ := shape.Attr("", "style")
		if kind, _ := data.Attr("", "ObjectType"); kind != "Note" ||
			data.Child(nsVMLExcel, "Visible").IsZero() && !strings.Contains(strings.ReplaceAll(style, " ", ""), "visibility:visible") {
			continue
		}
		number := func(s string) int {
			n, _ := strconv.Atoi(strings.TrimSpace(s))
			return max(0, min(n, spreadsheet.MaxRows-1))
		}
		at := strings.Split(data.Child(nsVMLExcel, "Anchor").Text(), ",")
		ref := spreadsheet.Ref{Row: number(data.Child(nsVMLExcel, "Row").Text()) + 1,
			Column: min(number(data.Child(nsVMLExcel, "Column").Text()), spreadsheet.MaxColumns-1) + 1}
		text, ok := texts[ref]
		if !ok || len(at) != 8 {
			continue
		}
		if shown++; shown > maxRemarks || len(p.objects) >= maxObjects {
			return limitError("a sheet shows more comments than layout places")
		}
		// 9,525 EMU make a pixel.
		marker := func(i int) drawing.CellMarker {
			return drawing.CellMarker{Column: min(number(at[i]), spreadsheet.MaxColumns-1), ColumnOffset: drawing.EMU(number(at[i+1])) * 9525,
				Row: number(at[i+2]), RowOffset: drawing.EMU(number(at[i+3])) * 9525}
		}
		p.objects = append(p.objects, &object{remark: &remark{ref, clipped(text)},
			anchor: drawing.SheetAnchor{Kind: drawing.TwoCellAnchor, From: marker(0), To: marker(4)}})
	}
	return nil
}

func clipped(text string) string { return strings.ToValidUTF8(text[:min(len(text), maxRemark)], "") }

// paragraph sets text wrapped to a width, from the top left.
func (b *builder) paragraph(text string, st *layout.Style, width layout.Length) ([]*layout.Line, layout.Length, error) {
	s, err := b.shape(layout.Paragraph{Spans: spans([]run{{text, st}}, true, false), Mark: st})
	if err != nil {
		return nil, 0, err
	}
	out, height := lines(s, max(width, layout.Point))
	return out, height, nil
}

func (b *builder) shownRemark(out *canvas, f frame, o *object, clip layout.Rect) error {
	p := f.p
	r := o.bounds(p)
	box := f.rect(r.X, r.Y, r.X+r.Width, r.Y+r.Height)
	c, ok := intersect(box, clip)
	if !ok {
		return nil
	}
	if err := b.spend(1 + len(o.remark.text)/64); err != nil {
		return err
	}
	block := &layout.Block{Source: &Note{p.src, o.remark.ref}, Clip: &c}
	fill, edge := "FFFFE1", gridline
	if p.setup.blackAndWhite {
		fill = "FFFFFF"
	}
	block.Fills = append(block.Fills, layout.Fill{Rect: box, Color: fill})
	for _, side := range []layout.Rect{
		{X: box.X, Y: box.Y, Width: box.Width, Height: edge}, {X: box.X, Y: box.Y + box.Height - edge, Width: box.Width, Height: edge},
		{X: box.X, Y: box.Y, Width: edge, Height: box.Height}, {X: box.X + box.Width - edge, Y: box.Y, Width: edge, Height: box.Height},
	} {
		block.Fills = append(block.Fills, layout.Fill{Rect: side, Color: "000000"})
	}
	st := b.font(spreadsheet.Font{Name: "Tahoma", SizePoints: 9}, "000000")
	set, _, err := b.paragraph(o.remark.text, st, r.Width-4*layout.Point)
	if err != nil {
		return err
	}
	for _, l := range set {
		moved := scaleLine(l, p.scale)
		moved.Shift(box.X+p.scaled(2*layout.Point), box.Y+p.scaled(2*layout.Point))
		block.Lines = append(block.Lines, moved)
		block.Fills = append(block.Fills, moved.Decorate()...)
	}
	out.objects = append(out.objects, block)
	return nil
}

// remarks sets the pages of comments that follow a sheet (ECMA-376 Part 1,
// 18.3.1.63, cellComments "atEnd").
func (b *builder) remarks(p *plan, maxPages int) error {
	if p.setup.comments != "atEnd" {
		return nil
	}
	m := &p.setup
	width, height := m.width-m.left-m.right, m.height-m.top-m.bottom
	list := p.s.Comments()
	if len(list) > maxRemarks {
		return limitError("a sheet has more comments than layout places")
	}
	var page []*layout.Block
	var y layout.Length
	flush := func() bool {
		if len(page) == 0 {
			return true
		}
		if len(p.tiles)+len(p.remarks) >= maxPages {
			b.note("layout.page-limit")
			return false
		}
		p.remarks = append(p.remarks, page)
		page, y = nil, 0
		return true
	}
	st := b.font(b.normal, "000000")
	for _, c := range list {
		if err := b.spend(1 + len(c.Text)/64); err != nil {
			return err
		}
		var block *layout.Block
		for _, text := range []string{"Cell: " + c.Ref.String(), "Comment: " + clipped(c.Text)} {
			set, _, err := b.paragraph(text, st, width)
			if err != nil {
				return err
			}
			for _, l := range set {
				if y+l.Height > height && y > 0 {
					if !flush() {
						return nil
					}
					block = nil
				}
				if block == nil {
					block = &layout.Block{Source: &Note{p.src, c.Ref}}
					page = append(page, block)
				}
				l.Shift(m.left, m.top+y-l.Top)
				y += l.Height
				block.Lines = append(block.Lines, l)
				block.Fills = append(block.Fills, l.Decorate()...)
			}
		}
		// A line's room between comments.
		y += st.Size
	}
	flush()
	return nil
}

func (b *builder) remarkPage(p *plan, blocks []*layout.Block, first bool, number, pages int) (*layout.Canvas, error) {
	page := &layout.Canvas{Width: p.setup.width, Height: p.setup.height, Source: &Page{Sheet: p.src, Number: number}, Blocks: blocks}
	marks, err := b.headerFooter(p, first, number, pages)
	if err != nil {
		return nil, err
	}
	page.Blocks = append(page.Blocks, marks...)
	return page, nil
}
