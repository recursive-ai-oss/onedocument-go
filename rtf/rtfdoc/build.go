package rtfdoc

// The model of an RTF file becomes the parts of a WordprocessingML package
// (ECMA-376 Part 1), which the document package then opens.

import (
	"bytes"
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/rtfread"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsW        = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR        = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsM        = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	nsA        = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsWP       = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	nsPic      = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	relBase    = nsR + "/"
	ctBase     = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	xmlHeader  = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"
	namespaces = ` xmlns:w="` + nsW + `" xmlns:r="` + nsR + `" xmlns:m="` + nsM + `" xmlns:wp="` + nsWP +
		`" xmlns:a="` + nsA + `" xmlns:pic="` + nsPic + `"`
)

// escape writes s as XML text or attribute value. Characters XML cannot hold
// are left out.
func escape(b *bytes.Buffer, s string) {
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\t', '\n', '\r':
			fmt.Fprintf(b, "&#%d;", r)
		default:
			if r >= 0x20 && r != 0xFFFE && r != 0xFFFF && utf8.ValidRune(r) {
				b.WriteRune(r)
			}
		}
	}
}

func escaped(s string) string {
	var b bytes.Buffer
	escape(&b, s)
	return b.String()
}

// el writes <w:name w:a="v" .../> from pairs of attribute names and values.
func el(b *bytes.Buffer, name string, attrs ...string) {
	tag(b, name, attrs...)
	b.WriteString("/>")
}

func tag(b *bytes.Buffer, name string, attrs ...string) {
	b.WriteString("<w:")
	b.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		b.WriteString(" w:")
		b.WriteString(attrs[i])
		b.WriteString(`="`)
		escape(b, attrs[i+1])
		b.WriteByte('"')
	}
}

func val(b *bytes.Buffer, name, v string) { el(b, name, "val", v) }

func num(n int) string { return strconv.Itoa(n) }

func onOff(b *bytes.Buffer, name string, on bool) {
	if on {
		el(b, name)
	} else {
		val(b, name, "0")
	}
}

// wrap puts what f writes into an element, or writes nothing when f does.
func wrap(b *bytes.Buffer, name string, f func()) {
	start := b.Len()
	b.WriteString("<w:" + name + ">")
	n := b.Len()
	f()
	if b.Len() == n {
		b.Truncate(start)
		return
	}
	b.WriteString("</w:" + name + ">")
}

type builder struct {
	stop *stop.Check
	m    *rtfread.Document
	lim  diag.Limits
	pkg  *opc.Package
	err  error

	main     *opc.Part
	styleIDs map[[2]int]string // by character flag and number
	styles   map[[2]int]*rtfread.Style
	lists    map[int]*rtfread.List

	notes    [2]bytes.Buffer // footnotes, endnotes
	noteRels [2]partRels
	noteID   [2]int
	comments bytes.Buffer
	comRels  partRels
	comDone  map[int]bool
	media    map[[32]byte]*opc.Part
	drawings int
	changes  int // ids of bookmarks and revisions
	marks    map[string]int
	markEnds map[string]bool
	headers  int
}

// partRels is where a story puts the relationships of its pictures.
type partRels struct {
	part *opc.Part
	ids  map[*opc.Part]string
}

func (x *builder) add(name, contentType string, data []byte) *opc.Part {
	p, err := x.pkg.Add(name, contentType, data)
	if err != nil && x.err == nil {
		x.err = err
	}
	return p
}

func (x *builder) relate(from *opc.Part, kind string, to *opc.Part) string {
	if from == nil || to == nil {
		return ""
	}
	rels, err := from.Relationships()
	if err != nil {
		if x.err == nil {
			x.err = err
		}
		return ""
	}
	return rels.Add(relBase+kind, to).ID
}

func part(root, inner string) []byte {
	return []byte(xmlHeader + "<w:" + root + namespaces + ">" + inner + "</w:" + root + ">")
}

func (x *builder) secondary(kind, root, inner string) *opc.Part {
	p := x.add("/word/"+kind+".xml", ctBase+kind+"+xml", part(root, inner))
	x.relate(x.main, kind, p)
	return p
}

func build(m *rtfread.Document, lim diag.Limits, check *stop.Check) (*document.Document, error) {
	lim = lim.WithDefaults()
	x := &builder{stop: check, m: m, lim: lim, pkg: opc.New(opc.WithLimits(lim)), styleIDs: map[[2]int]string{},
		styles: map[[2]int]*rtfread.Style{}, lists: map[int]*rtfread.List{}, media: map[[32]byte]*opc.Part{},
		marks: map[string]int{}, markEnds: map[string]bool{}, comDone: map[int]bool{}}
	const name = "/word/document.xml"
	x.main = x.add(name, ctBase+"document.main+xml", nil)
	if x.err != nil {
		return nil, x.err
	}
	x.pkg.Relationships().Add(relBase+"officeDocument", x.main)
	for _, l := range m.Lists {
		x.lists[l.ID] = l
	}
	x.styleSheet()
	x.fontTable()
	x.settings()
	x.numbering()
	// The note and comment parts exist before the text, so that pictures in
	// them have somewhere to be related from.
	if len(m.Comments) > 0 {
		x.comRels = partRels{part: x.secondary("comments", "comments", "")}
	}
	var body bytes.Buffer
	x.body(&body)
	if x.main != nil {
		x.main.SetData(part("document", "<w:body>"+body.String()+"</w:body>"))
	}
	for i, kind := range [2]string{"footnote", "endnote"} {
		if p := x.noteRels[i].part; p != nil {
			sep := `<w:` + kind + ` w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:` + kind + `>` +
				`<w:` + kind + ` w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:` + kind + `>`
			p.SetData(part(kind+"s", sep+x.notes[i].String()))
		}
	}
	if p := x.comRels.part; p != nil {
		p.SetData(part("comments", x.comments.String()))
	}
	if x.err != nil {
		return nil, x.err
	}
	var out bytes.Buffer
	if _, err := x.pkg.WriteZipTo(&out); err != nil {
		return nil, err
	}
	d, err := document.OpenBytes(out.Bytes(), document.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	return d, properties(d, m.Info)
}

func properties(d *document.Document, i rtfread.Info) error {
	p, err := d.Properties()
	if err != nil {
		return err
	}
	for _, f := range []struct {
		field docprops.Field
		value string
	}{{docprops.Title, i.Title}, {docprops.Subject, i.Subject}, {docprops.Creator, i.Author}, {docprops.Keywords, i.Keywords},
		{docprops.Description, i.Comment}, {docprops.LastModifiedBy, i.Operator}, {docprops.Category, i.Category},
		{docprops.Company, i.Company}, {docprops.Manager, i.Manager}} {
		if f.value != "" {
			if err := p.Set(f.field, f.value); err != nil {
				return err
			}
		}
	}
	for _, f := range []struct {
		field docprops.Field
		t     [5]int
	}{{docprops.Created, i.Created}, {docprops.Modified, i.Revised}} {
		if t := f.t; t[0] > 0 && t[0] <= 9999 && t[1] >= 1 && t[1] <= 12 && t[2] >= 1 && t[2] <= 31 {
			if err := p.SetTime(f.field, time.Date(t[0], time.Month(t[1]), t[2], t[3], t[4], 0, 0, time.UTC)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (x *builder) body(b *bytes.Buffer) {
	sections := x.m.Sections
	for _, s := range sections {
		x.findMarks(s.Blocks)
	}
	rels := &partRels{part: x.main}
	for i, s := range sections {
		var sect bytes.Buffer
		x.sectPr(&sect, s)
		if i == len(sections)-1 {
			x.blocks(b, s.Blocks, rels, sect.String(), false)
		} else {
			x.blocks(b, s.Blocks, rels, sect.String(), true)
		}
	}
}

// findMarks notes which bookmarks have an end.
func (x *builder) findMarks(blocks []rtfread.Block) {
	for _, bl := range blocks {
		if bl.Table != nil {
			for _, r := range bl.Table.Rows {
				for _, c := range r.Cells {
					x.findMarks(c)
				}
			}
			continue
		}
		for _, in := range bl.Para.Inlines {
			if in.Kind == rtfread.BookmarkEnd {
				x.markEnds[in.Text] = true
			}
		}
	}
}

// blocks writes a story, a cell or a section. sect is the section's
// properties, which the last paragraph holds when inPara is set and the body
// otherwise.
func (x *builder) blocks(b *bytes.Buffer, blocks []rtfread.Block, rels *partRels, sect string, inPara bool) {
	for i, bl := range blocks {
		if x.stop.Stopped() {
			return
		}
		switch {
		case bl.Table != nil:
			x.table(b, bl.Table, rels)
		case inPara && i == len(blocks)-1:
			x.paragraph(b, bl.Para, rels, sect)
		default:
			x.paragraph(b, bl.Para, rels, "")
		}
	}
	endsInTable := len(blocks) == 0 || blocks[len(blocks)-1].Table != nil
	switch {
	case inPara && endsInTable:
		b.WriteString("<w:p><w:pPr>" + sect + "</w:pPr></w:p>")
	case endsInTable:
		b.WriteString("<w:p/>")
	}
	if !inPara {
		b.WriteString(sect)
	}
}

var sectionBreaks = map[string]bool{"continuous": true, "nextColumn": true, "evenPage": true, "oddPage": true}

func (x *builder) sectPr(b *bytes.Buffer, s *rtfread.Section) {
	p := x.m.Resolve(s.Props)
	b.WriteString("<w:sectPr>")
	for _, side := range []struct {
		kind, root string
		stories    [3]*rtfread.Note
	}{{"header", "hdr", s.Headers}, {"footer", "ftr", s.Footers}} {
		for i, t := range [3]string{"default", "first", "even"} {
			story := side.stories[i]
			if story == nil {
				continue
			}
			x.headers++
			h := x.add("/word/"+side.kind+num(x.headers)+".xml", ctBase+side.kind+"+xml", nil)
			if h == nil {
				continue
			}
			var content bytes.Buffer
			x.findMarks(story.Blocks)
			x.blocks(&content, story.Blocks, &partRels{part: h}, "", false)
			h.SetData(part(side.root, content.String()))
			b.WriteString(`<w:` + side.kind + `Reference w:type="` + t + `" r:id="` + x.relate(x.main, side.kind, h) + `"/>`)
		}
	}
	if sectionBreaks[p.Break] {
		val(b, "type", p.Break)
	}
	if p.Landscape {
		el(b, "pgSz", "w", num(p.Width), "h", num(p.Height), "orient", "landscape")
	} else {
		el(b, "pgSz", "w", num(p.Width), "h", num(p.Height))
	}
	el(b, "pgMar", "top", num(p.Top), "right", num(max(p.Right, 0)), "bottom", num(p.Bottom), "left", num(max(p.Left, 0)),
		"header", num(p.Header), "footer", num(p.Footer), "gutter", num(p.Gutter))
	var pg []string
	if p.PageFormat != "" {
		pg = append(pg, "fmt", p.PageFormat)
	}
	if p.Restart {
		pg = append(pg, "start", num(max(p.PageStart, 0)))
	}
	if pg != nil {
		el(b, "pgNumType", pg...)
	}
	cols := []string{"num", num(p.Columns), "space", num(p.ColumnSpace)}
	if p.LineBetween {
		cols = append(cols, "sep", "1")
	}
	if p.Columns > 1 && len(p.ColumnWidths) > 0 {
		tag(b, "cols", append(cols, "equalWidth", "0")...)
		b.WriteByte('>')
		for i := range p.Columns {
			w, gap := 1440, 0
			if i < len(p.ColumnWidths) && p.ColumnWidths[i] > 0 {
				w = p.ColumnWidths[i]
			}
			if i < len(p.ColumnGaps) {
				gap = p.ColumnGaps[i]
			}
			el(b, "col", "w", num(w), "space", num(gap))
		}
		b.WriteString("</w:cols>")
	} else {
		el(b, "cols", cols...)
	}
	if p.VAlign != "" {
		val(b, "vAlign", p.VAlign)
	}
	if p.TitlePage {
		el(b, "titlePg")
	}
	if p.RTL {
		el(b, "bidi")
	}
	b.WriteString("</w:sectPr>")
}
