// Package flowdocx makes a word-processing document of the block tree of
// package layout/pages (ECMA-376 Part 1, clause 17).
package flowdocx

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsW        = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR        = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsA        = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsWP       = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	nsPic      = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	ctBase     = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	xmlHeader  = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\r\n"
	namespaces = ` xmlns:w="` + nsW + `" xmlns:r="` + nsR + `" xmlns:wp="` + nsWP + `" xmlns:a="` + nsA +
		`" xmlns:pic="` + nsPic + `"`
	// textWidth is the width of the text on a letter page with inch margins.
	textWidth = 9360
)

// story is a part that text is written to, with the relationships it needs.
type story struct {
	part  *opc.Part
	links map[string]string
	media map[*opc.Part]string
}

type builder struct {
	// format names the source, for the codes of losses.
	format string
	loss   *diag.LossReport
	stop   *stop.Check
	d      *flow.Document
	pkg    *opc.Package
	err    error

	story     *story
	note      bool // writing a note
	styles    []styleDef
	styleIDs  map[string]string
	ids       map[string]bool
	lists     map[int]*list
	order     []*list
	media     map[[32]byte]*opc.Part
	noteID    []int // ids of the notes by index, 0 until written
	notes     [2]bytes.Buffer
	noteStory [2]*story
	drawings  int
	marks     int
	names     map[string]bool
	code      bool // an InlineCode run was written
}

type styleDef struct {
	id, name string
	format   flow.Format
	heading  int
}

type list struct {
	num    int
	levels [9]struct {
		set     bool
		ordered bool
		typ     string
		start   int
	}
}

// Build makes a document of d. d.Styles gives the formatting of the styles the
// blocks name; runs state only what differs from their paragraph's style.
func Build(d *flow.Document, lim diag.Limits, check *stop.Check, format string, loss *diag.LossReport) (*document.Document, error) {
	lim = lim.WithDefaults()
	b := &builder{stop: check, d: d, format: format, loss: loss, pkg: opc.New(opc.WithLimits(lim)), styleIDs: map[string]string{}, ids: map[string]bool{},
		lists: map[int]*list{}, media: map[[32]byte]*opc.Part{}, noteID: make([]int, len(d.Notes)), names: map[string]bool{}}
	for _, id := range []string{"Normal", "Hyperlink", "InlineCode", "TableGrid", "FootnoteText", "FootnoteReference",
		"EndnoteText", "EndnoteReference"} {
		b.ids[strings.ToLower(id)] = true
	}
	main := b.add("/word/document.xml", ctBase+"document.main+xml", nil)
	if b.err != nil {
		return nil, b.err
	}
	b.pkg.Relationships().Add(nsR+"/officeDocument", main)
	b.story = newStory(main)
	var body bytes.Buffer
	b.blocks(&body, d.Blocks, 0)
	if n := len(d.Blocks); n > 0 && d.Blocks[n-1].Kind == flow.Table {
		body.WriteString("<w:p/>")
	}
	body.WriteString(`<w:sectPr><w:pgSz w:w="12240" w:h="15840"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="708" w:footer="708" w:gutter="0"/></w:sectPr>`)
	if main != nil {
		main.SetData(part("document", "<w:body>"+body.String()+"</w:body>"))
	}
	for i, kind := range [2]string{"footnote", "endnote"} {
		if s := b.noteStory[i]; s != nil && s.part != nil {
			sep := `<w:` + kind + ` w:type="separator" w:id="-1"><w:p><w:r><w:separator/></w:r></w:p></w:` + kind + `>` +
				`<w:` + kind + ` w:type="continuationSeparator" w:id="0"><w:p><w:r><w:continuationSeparator/></w:r></w:p></w:` + kind + `>`
			s.part.SetData(part(kind+"s", sep+b.notes[i].String()))
		}
	}
	b.secondary(main, "styles", "styles", b.styleSheet())
	if len(b.order) > 0 {
		b.secondary(main, "numbering", "numbering", b.numbering())
	}
	if b.err != nil {
		return nil, b.err
	}
	var out bytes.Buffer
	if _, err := b.pkg.WriteZipTo(&out); err != nil {
		return nil, err
	}
	doc, err := document.OpenBytes(out.Bytes(), document.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	return doc, b.properties(doc)
}

func (b *builder) properties(doc *document.Document) error {
	d := b.d
	values := []struct {
		field docprops.Field
		value string
	}{{docprops.Title, d.Title}, {docprops.Subject, d.Subject}, {docprops.Creator, d.Author}, {docprops.Keywords, d.Keywords},
		{docprops.Description, d.Description}}
	if !slices.ContainsFunc(values, func(v struct {
		field docprops.Field
		value string
	}) bool {
		return v.value != ""
	}) {
		return nil
	}
	p, err := doc.Properties()
	if err != nil {
		return err
	}
	for _, v := range values {
		if v.value != "" {
			if err := p.Set(v.field, xmlText(v.value)); err != nil {
				return err
			}
		}
	}
	return nil
}

func newStory(p *opc.Part) *story {
	return &story{part: p, links: map[string]string{}, media: map[*opc.Part]string{}}
}

func (b *builder) add(name, contentType string, data []byte) *opc.Part {
	p, err := b.pkg.Add(name, contentType, data)
	if err != nil && b.err == nil {
		b.err = err
	}
	return p
}

func (b *builder) rels(p *opc.Part) *opc.Relationships {
	if p == nil {
		return nil
	}
	rels, err := p.Relationships()
	if err != nil && b.err == nil {
		b.err = err
	}
	return rels
}

func (b *builder) secondary(main *opc.Part, kind, root, inner string) *opc.Part {
	p := b.add("/word/"+kind+".xml", ctBase+kind+"+xml", part(root, inner))
	if r := b.rels(main); r != nil && p != nil {
		r.Add(nsR+"/"+kind, p)
	}
	return p
}

func part(root, inner string) []byte {
	return []byte(xmlHeader + "<w:" + root + namespaces + ">" + inner + "</w:" + root + ">")
}

func valid(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r >= 0x20 && r != 0xFFFE && r != 0xFFFF && utf8.ValidRune(r)
}

// xmlText leaves out what XML cannot hold.
func xmlText(s string) string {
	return strings.Map(func(r rune) rune {
		if valid(r) {
			return r
		}
		return -1
	}, s)
}

// target percent-encodes what a relationship target cannot hold: it is a URI
// (ECMA-376 Part 2, 9.3), and RFC 3986 leaves these characters out, the
// brackets everywhere but around a host and "#" everywhere but once.
func target(s string) string {
	host := 0 // where the authority ends
	if i := strings.Index(s, "//"); i >= 0 {
		host = len(s)
		if j := strings.IndexAny(s[i+2:], "/?#"); j >= 0 {
			host = i + 2 + j
		}
	}
	hex := func(i int) bool { return i < len(s) && strings.IndexByte("0123456789abcdefABCDEF", s[i]) >= 0 }
	var b strings.Builder
	fragment := false
	for i := range len(s) {
		c := s[i]
		if c <= ' ' || c == 0x7f || strings.IndexByte("\"<>\\^`{|}", c) >= 0 || (c == '[' || c == ']') && i >= host ||
			c == '%' && !(hex(i+1) && hex(i+2)) || c == '#' && fragment {
			fmt.Fprintf(&b, "%%%02X", c)
			continue
		}
		fragment = fragment || c == '#'
		b.WriteByte(c)
	}
	return b.String()
}

// escape writes s as XML text or attribute value.
func escape(w *bytes.Buffer, s string) {
	for _, r := range s {
		switch r {
		case '&':
			w.WriteString("&amp;")
		case '<':
			w.WriteString("&lt;")
		case '>':
			w.WriteString("&gt;")
		case '"':
			w.WriteString("&quot;")
		case '\t':
			w.WriteString("&#9;")
		case '\n':
			w.WriteString("&#10;")
		case '\r':
			w.WriteString("&#13;")
		default:
			if valid(r) {
				w.WriteRune(r)
			}
		}
	}
}

// el writes <w:name w:a="v" .../> from pairs of attribute names and values.
func el(w *bytes.Buffer, name string, attrs ...string) {
	tag(w, name, attrs...)
	w.WriteString("/>")
}

func tag(w *bytes.Buffer, name string, attrs ...string) {
	w.WriteString("<w:")
	w.WriteString(name)
	for i := 0; i+1 < len(attrs); i += 2 {
		w.WriteString(" w:")
		w.WriteString(attrs[i])
		w.WriteString(`="`)
		escape(w, attrs[i+1])
		w.WriteByte('"')
	}
}

// wrap puts what f writes into an element, or writes nothing when f does.
func wrap(w *bytes.Buffer, name string, f func()) {
	start := w.Len()
	w.WriteString("<w:" + name + ">")
	n := w.Len()
	f()
	if w.Len() == n {
		w.Truncate(start)
		return
	}
	w.WriteString("</w:" + name + ">")
}

func num(n int) string { return strconv.Itoa(n) }

// styleID returns the id of the style of a name, defining it on first use.
func (b *builder) styleID(name string, heading int) string {
	if name == "" {
		return ""
	}
	if id, ok := b.styleIDs[name]; ok {
		return id
	}
	var s strings.Builder
	for _, r := range name {
		if r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			s.WriteRune(r)
		}
	}
	base := s.String()
	if heading > 0 {
		base = "Heading" + num(heading)
	}
	if base == "" || len(base) > 200 {
		base = "Style"
	}
	id := base
	for i := 2; b.ids[strings.ToLower(id)]; i++ {
		id = base + num(i)
	}
	b.ids[strings.ToLower(id)] = true
	b.styleIDs[name] = id
	b.styles = append(b.styles, styleDef{id: id, name: name, format: b.d.Styles[name], heading: heading})
	return id
}

// base is the formatting text of a paragraph of the style has without any of
// its own.
func (b *builder) base(style string) flow.Format {
	f := b.d.Styles[style]
	if f.Color == "" {
		f.Color = b.d.Color
	}
	if f.Size == 0 {
		f.Size = b.d.Size
	}
	if f.Font == "" {
		f.Font = b.d.Font
	}
	if f.Lang == "" {
		f.Lang = b.d.Lang
	}
	return f
}

// runProps writes the properties in which f differs from base (ECMA-376 Part
// 1, 17.3.2), in the order of the schema.
func (b *builder) runProps(w *bytes.Buffer, f, base flow.Format) {
	if f.Color == "" {
		f.Color = b.d.Color
	}
	if f.Size == 0 {
		f.Size = b.d.Size
	}
	if f.Font == "" {
		f.Font = b.d.Font
	}
	if f.Lang == "" {
		f.Lang = b.d.Lang
	}
	toggle := func(name string, v, from bool) {
		switch {
		case v == from:
		case v:
			el(w, name)
		default:
			el(w, name, "val", "0")
		}
	}
	if f.Font != base.Font && f.Font != "" {
		el(w, "rFonts", "ascii", f.Font, "hAnsi", f.Font, "eastAsia", f.Font, "cs", f.Font)
	}
	toggle("b", f.Bold, base.Bold)
	toggle("bCs", f.Bold, base.Bold)
	toggle("i", f.Italic, base.Italic)
	toggle("iCs", f.Italic, base.Italic)
	toggle("caps", f.Caps, base.Caps)
	toggle("smallCaps", f.SmallCaps, base.SmallCaps)
	toggle("strike", f.Strike, base.Strike)
	if f.Color != base.Color {
		if f.Color == "" {
			el(w, "color", "val", "auto")
		} else {
			el(w, "color", "val", f.Color)
		}
	}
	if f.Size != base.Size && f.Size > 0 {
		el(w, "sz", "val", num(f.Size))
		el(w, "szCs", "val", num(f.Size))
	}
	if f.Underline != base.Underline {
		if f.Underline {
			el(w, "u", "val", "single")
		} else {
			el(w, "u", "val", "none")
		}
	}
	if f.Fill != base.Fill && f.Fill != "" {
		el(w, "shd", "val", "clear", "color", "auto", "fill", f.Fill)
	}
	if f.Vert != base.Vert {
		el(w, "vertAlign", "val", [...]string{"subscript", "baseline", "superscript"}[f.Vert+1])
	}
	toggle("rtl", f.RTL, base.RTL)
	if f.Lang != base.Lang && f.Lang != "" {
		el(w, "lang", "val", f.Lang)
	}
}

func (b *builder) styleSheet() string {
	var w bytes.Buffer
	w.WriteString("<w:docDefaults><w:rPrDefault>")
	wrap(&w, "rPr", func() {
		b.runProps(&w, flow.Format{}, flow.Format{})
	})
	w.WriteString(`</w:rPrDefault><w:pPrDefault/></w:docDefaults>`)
	w.WriteString(`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>`)
	for _, s := range b.styles {
		tag(&w, "style", "type", "paragraph", "styleId", s.id)
		w.WriteString(">")
		el(&w, "name", "val", s.name)
		el(&w, "basedOn", "val", "Normal")
		el(&w, "next", "val", "Normal")
		w.WriteString("<w:qFormat/>")
		if s.heading > 0 {
			w.WriteString("<w:pPr><w:keepNext/>")
			el(&w, "outlineLvl", "val", num(s.heading-1))
			w.WriteString("</w:pPr>")
		}
		wrap(&w, "rPr", func() { b.runProps(&w, b.base(s.name), b.base("")) })
		w.WriteString("</w:style>")
	}
	w.WriteString(`<w:style w:type="character" w:styleId="Hyperlink"><w:name w:val="Hyperlink"/><w:rPr><w:color w:val="0563C1"/><w:u w:val="single"/></w:rPr></w:style>`)
	if b.code {
		w.WriteString(`<w:style w:type="character" w:styleId="InlineCode"><w:name w:val="Inline Code"/><w:rPr><w:rFonts w:ascii="Consolas" w:hAnsi="Consolas" w:cs="Consolas"/></w:rPr></w:style>`)
	}
	w.WriteString(`<w:style w:type="table" w:styleId="TableGrid"><w:name w:val="Table Grid"/><w:tblPr><w:tblBorders>` +
		`<w:top w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:left w:val="single" w:sz="4" w:space="0" w:color="auto"/>` +
		`<w:bottom w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:right w:val="single" w:sz="4" w:space="0" w:color="auto"/>` +
		`<w:insideH w:val="single" w:sz="4" w:space="0" w:color="auto"/><w:insideV w:val="single" w:sz="4" w:space="0" w:color="auto"/>` +
		`</w:tblBorders><w:tblCellMar><w:left w:w="108" w:type="dxa"/><w:right w:w="108" w:type="dxa"/></w:tblCellMar></w:tblPr></w:style>`)
	for _, k := range []string{"Footnote", "Endnote"} {
		if b.noteStory[map[string]int{"Footnote": 0, "Endnote": 1}[k]] == nil {
			continue
		}
		low := strings.ToLower(k)
		w.WriteString(`<w:style w:type="paragraph" w:styleId="` + k + `Text"><w:name w:val="` + low + ` text"/><w:basedOn w:val="Normal"/></w:style>`)
		w.WriteString(`<w:style w:type="character" w:styleId="` + k + `Reference"><w:name w:val="` + low + ` reference"/><w:rPr><w:vertAlign w:val="superscript"/></w:rPr></w:style>`)
	}
	return w.String()
}

func (b *builder) numbering() string {
	var w bytes.Buffer
	for _, l := range b.order {
		tag(&w, "abstractNum", "abstractNumId", num(l.num-1))
		w.WriteString(`><w:multiLevelType w:val="hybridMultilevel"/>`)
		// A level the list does not use takes the kind of the nearest one.
		kind := 0
		for !l.levels[kind].set && kind < 8 {
			kind++
		}
		for i := range 9 {
			if l.levels[i].set {
				kind = i
			}
			lv := l.levels[kind]
			format, text := "bullet", [...]string{"\u2022", "\u25e6", "\u25aa"}[i%3]
			if lv.ordered {
				format, text = "decimal", "%"+num(i+1)+"."
				switch lv.typ {
				case "a":
					format = "lowerLetter"
				case "A":
					format = "upperLetter"
				case "i":
					format = "lowerRoman"
				case "I":
					format = "upperRoman"
				}
			} else if lv.typ == "circle" {
				text = "\u25e6"
			} else if lv.typ == "square" {
				text = "\u25aa"
			}
			start := 1
			if l.levels[i].set && lv.ordered {
				start = max(l.levels[i].start, 0)
			}
			tag(&w, "lvl", "ilvl", num(i))
			w.WriteString(">")
			el(&w, "start", "val", num(start))
			el(&w, "numFmt", "val", format)
			el(&w, "lvlText", "val", text)
			el(&w, "lvlJc", "val", "left")
			w.WriteString("<w:pPr>")
			el(&w, "ind", "left", num(720*(i+1)), "hanging", "360")
			w.WriteString("</w:pPr></w:lvl>")
		}
		w.WriteString("</w:abstractNum>")
	}
	for _, l := range b.order {
		tag(&w, "num", "numId", num(l.num))
		w.WriteString(">")
		el(&w, "abstractNumId", "val", num(l.num-1))
		w.WriteString("</w:num>")
	}
	return w.String()
}

// listOf records what an item says of its list and returns its number.
func (b *builder) listOf(it *flow.Item) int {
	l := b.lists[it.List]
	if l == nil {
		l = &list{num: len(b.order) + 1}
		b.lists[it.List] = l
		b.order = append(b.order, l)
	}
	level := min(max(it.Level, 0), 8)
	if lv := &l.levels[level]; !lv.set {
		lv.set, lv.ordered, lv.typ, lv.start = true, it.Ordered, it.Type, it.Number
	}
	return l.num
}

// maxTables is the deepest tables are nested.
const maxTables = 32

// blocks writes blocks; depth is the number of tables around them.
func (b *builder) blocks(w *bytes.Buffer, list []*flow.Block, depth int) {
	table := false
	for _, bl := range list {
		if b.stop.Stopped() {
			return
		}
		switch bl.Kind {
		case flow.Paragraph:
			b.paragraph(w, bl, "")
		case flow.Table:
			if table {
				w.WriteString("<w:p/>")
			}
			b.table(w, bl.Table, depth+1)
		case flow.Rule:
			w.WriteString(`<w:p><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="6" w:space="1" w:color="auto"/></w:pBdr></w:pPr></w:p>`)
		case flow.PageBreak:
			w.WriteString(`<w:p><w:r><w:br w:type="page"/></w:r></w:p>`)
		case flow.Section, flow.Aside:
			b.blocks(w, bl.Blocks, depth)
		}
		table = bl.Kind == flow.Table
	}
}

func border(w *bytes.Buffer, side string, e flow.Border) {
	if e.Width <= 0 {
		return
	}
	c := e.Color
	if c == "" {
		c = "auto"
	}
	el(w, side, "val", "single", "sz", num(min(max(e.Width, 2), 96)), "space", "0", "color", c)
}

func (b *builder) paragraph(w *bytes.Buffer, p *flow.Block, noteMark string) {
	w.WriteString("<w:p>")
	style := b.styleID(p.Style, p.Heading)
	if style == "" && noteMark != "" {
		style = noteMark + "Text"
	}
	props := p.Props
	wrap(w, "pPr", func() {
		if style != "" {
			el(w, "pStyle", "val", style)
		}
		if props.PageBreakBefore {
			el(w, "pageBreakBefore")
		}
		it := p.List
		if it != nil && !it.Continued {
			n := b.listOf(it)
			w.WriteString("<w:numPr>")
			el(w, "ilvl", "val", num(min(max(it.Level, 0), 8)))
			el(w, "numId", "val", num(n))
			w.WriteString("</w:numPr>")
		}
		wrap(w, "pBdr", func() {
			border(w, "top", props.BorderTop)
			border(w, "left", props.BorderLeft)
			border(w, "bottom", props.BorderBottom)
			border(w, "right", props.BorderRight)
		})
		if props.Fill != "" {
			el(w, "shd", "val", "clear", "color", "auto", "fill", props.Fill)
		}
		if props.RTL {
			el(w, "bidi")
		}
		var spacing []string
		if it == nil && (props.SpaceBefore > 0 || props.SpaceAfter > 0 || props.Line > 0) || p.Code {
			spacing = append(spacing, "before", num(props.SpaceBefore), "after", num(props.SpaceAfter))
		}
		if props.Line > 0 {
			spacing = append(spacing, "line", num(props.Line), "lineRule", "auto")
		}
		if len(spacing) > 0 {
			el(w, "spacing", spacing...)
		}
		left, right := props.IndentLeft, props.IndentRight
		if props.RTL {
			left, right = right, left
		}
		var ind []string
		switch {
		case it != nil:
			// The level of the list gives the indent; a quotation adds to it.
			base := 720 * (min(max(it.Level, 0), 8) + 1)
			if it.Continued || p.Quote > 0 {
				ind = append(ind, "left", num(base+720*p.Quote))
				if !it.Continued {
					ind = append(ind, "hanging", "360")
				}
			}
		default:
			if left != 0 {
				ind = append(ind, "left", num(left))
			}
			if right != 0 {
				ind = append(ind, "right", num(right))
			}
			if props.FirstLine > 0 {
				ind = append(ind, "firstLine", num(props.FirstLine))
			} else if props.FirstLine < 0 {
				ind = append(ind, "hanging", num(-props.FirstLine))
			}
		}
		if len(ind) > 0 {
			el(w, "ind", ind...)
		}
		jc := ""
		switch props.Align {
		case "left":
			jc = "left"
			if props.RTL {
				jc = "right"
			}
		case "right":
			jc = "right"
			if props.RTL {
				jc = "left"
			}
		case "center":
			jc = "center"
		case "justify":
			jc = "both"
		}
		if jc != "" {
			el(w, "jc", "val", jc)
		}
	})
	if noteMark != "" {
		w.WriteString(`<w:r><w:rPr><w:rStyle w:val="` + noteMark + `Reference"/></w:rPr><w:` + strings.ToLower(noteMark) +
			`Ref/></w:r><w:r><w:t xml:space="preserve"> </w:t></w:r>`)
	}
	base := b.base(p.Style)
	if it := p.List; it != nil && it.Task > 0 && !it.Continued {
		b.run(w, [...]string{"\u2610 ", "\u2612 "}[min(it.Task, 2)-1], base, base, "")
	}
	b.inlines(w, p, base)
	w.WriteString("</w:p>")
}

// run writes text as one run, tabs and line breaks as their elements.
func (b *builder) run(w *bytes.Buffer, text string, f, base flow.Format, style string) {
	w.WriteString("<w:r>")
	wrap(w, "rPr", func() {
		if style != "" {
			el(w, "rStyle", "val", style)
		}
		b.runProps(w, f, base)
	})
	for text != "" {
		i := strings.IndexAny(text, "\t\n\r")
		s := text
		if i >= 0 {
			s = text[:i]
		}
		if s != "" {
			w.WriteString(`<w:t xml:space="preserve">`)
			escape(w, s)
			w.WriteString("</w:t>")
		}
		if i < 0 {
			break
		}
		switch text[i] {
		case '\t':
			el(w, "tab")
		case '\n':
			el(w, "br")
		}
		text = text[i+1:]
	}
	w.WriteString("</w:r>")
}

func (b *builder) inlines(w *bytes.Buffer, p *flow.Block, base flow.Format) {
	var link *flow.Link
	open := false
	shut := func() {
		if open {
			w.WriteString("</w:hyperlink>")
			open = false
		}
		link = nil
	}
	for _, in := range p.Inlines {
		if in.Link != link {
			shut()
			link = in.Link
			open = b.hyperlink(w, link)
		}
		style := ""
		f, from := in.Format, base
		if open {
			style = "Hyperlink"
			// What the style gives need not be repeated.
			from.Color, from.Underline = "0563C1", true
			if f.Color == "" || f.Color == "0000EE" {
				f.Color = "0563C1"
			}
		}
		if f.Mono && f.Font == "" {
			style, b.code = "InlineCode", true
			if open {
				style = "Hyperlink"
				f.Font = "Consolas"
			}
		}
		switch in.Kind {
		case flow.Text, flow.Math:
			b.run(w, in.Text, f, from, style)
		case flow.Break:
			b.run(w, "\n", f, from, style)
		case flow.Picture:
			b.picture(w, in.Image)
		case flow.Anchor:
			if in.Text != "" && !b.names[in.Text] && !b.note {
				b.names[in.Text] = true
				b.marks++
				el(w, "bookmarkStart", "id", num(b.marks), "name", in.Text)
				el(w, "bookmarkEnd", "id", num(b.marks))
			}
		case flow.NoteRef:
			b.noteRef(w, in.Note)
		}
	}
	shut()
}

func (b *builder) hyperlink(w *bytes.Buffer, l *flow.Link) bool {
	if l == nil || l.URL == "" && l.Anchor == "" {
		return false
	}
	w.WriteString("<w:hyperlink")
	if l.URL != "" {
		url := target(xmlText(l.URL))
		id, ok := b.story.links[url]
		if !ok {
			rels := b.rels(b.story.part)
			if rels == nil {
				return false
			}
			id = rels.AddExternal(nsR+"/hyperlink", url).ID
			b.story.links[url] = id
		}
		w.WriteString(` r:id="`)
		escape(w, id)
		w.WriteByte('"')
	}
	for _, a := range [2][2]string{{"anchor", l.Anchor}, {"tooltip", l.Title}} {
		if a[1] != "" {
			w.WriteString(" w:" + a[0] + `="`)
			escape(w, a[1])
			w.WriteByte('"')
		}
	}
	w.WriteString(">")
	return true
}

func (b *builder) picture(w *bytes.Buffer, img *flow.Image) {
	if img == nil || img.ContentType == "" || b.story.part == nil {
		return
	}
	sum := sha256.Sum256(img.Data)
	media := b.media[sum]
	if media == nil {
		media = b.add("/word/media/image"+num(len(b.media)+1)+"."+img.Ext, img.ContentType, img.Data)
		if media == nil {
			return
		}
		b.media[sum] = media
	}
	id, ok := b.story.media[media]
	if !ok {
		rels := b.rels(b.story.part)
		if rels == nil {
			return
		}
		id = rels.Add(nsR+"/image", media).ID
		b.story.media[media] = id
	}
	width, height := int64(max(img.Width, 1))*9525, int64(max(img.Height, 1))*9525
	const widest = textWidth * 635
	if width > widest {
		height = max(1, int64(float64(height)*(float64(widest)/float64(width))))
		width = widest
	}
	height = min(height, 20_000_000)
	b.drawings++
	cx, cy, n := strconv.FormatInt(width, 10), strconv.FormatInt(height, 10), num(b.drawings)
	w.WriteString(`<w:r><w:drawing><wp:inline distT="0" distB="0" distL="0" distR="0"><wp:extent cx="` + cx + `" cy="` + cy +
		`"/><wp:docPr id="` + n + `" name="Picture ` + n + `"`)
	if img.Alt != "" {
		w.WriteString(` descr="`)
		escape(w, img.Alt)
		w.WriteByte('"')
	}
	w.WriteString(`/><a:graphic><a:graphicData uri="` + nsPic + `"><pic:pic><pic:nvPicPr><pic:cNvPr id="` + n + `" name="image"/><pic:cNvPicPr/></pic:nvPicPr>` +
		`<pic:blipFill><a:blip r:embed="` + id + `"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill><pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="` +
		cx + `" cy="` + cy + `"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr></pic:pic></a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`)
}

func (b *builder) noteRef(w *bytes.Buffer, i int) {
	if b.note || i < 0 || i >= len(b.d.Notes) {
		return
	}
	n := b.d.Notes[i]
	k, kind, name := 0, "footnote", "Footnote"
	if n.Endnote {
		k, kind, name = 1, "endnote", "Endnote"
	}
	if b.noteStory[k] == nil {
		p := b.add("/word/"+kind+"s.xml", ctBase+kind+"s+xml", nil)
		if main := b.pkg.MainPart(); main != nil && p != nil {
			if r := b.rels(main); r != nil {
				r.Add(nsR+"/"+kind+"s", p)
			}
		}
		b.noteStory[k] = newStory(p)
	}
	id := b.noteID[i]
	if id == 0 {
		id = i + 1
		b.noteID[i] = id
		outer := b.story
		b.story, b.note = b.noteStory[k], true
		var text bytes.Buffer
		blocks := n.Blocks
		if len(blocks) == 0 || blocks[0].Kind != flow.Paragraph {
			blocks = append([]*flow.Block{{Kind: flow.Paragraph}}, blocks...)
		}
		b.paragraph(&text, blocks[0], name)
		b.blocks(&text, blocks[1:], 0)
		b.story, b.note = outer, false
		tag(&b.notes[k], kind, "id", num(id))
		b.notes[k].WriteString(">")
		b.notes[k].Write(text.Bytes())
		b.notes[k].WriteString("</w:" + kind + ">")
	}
	w.WriteString(`<w:r><w:rPr><w:rStyle w:val="` + name + `Reference"/></w:rPr>`)
	el(w, kind+"Reference", "id", num(id))
	w.WriteString("</w:r>")
}

// maxFilled is the most empty columns a row is filled out over with empty cells.
const maxFilled = 64

func (b *builder) table(w *bytes.Buffer, t *flow.Grid, depth int) {
	columns := len(t.Widths)
	for _, r := range t.Rows {
		for _, c := range r.Cells {
			columns = max(columns, c.Column+max(c.ColSpan, 1))
		}
	}
	columns = min(columns, 1000)
	if columns == 0 || len(t.Rows) == 0 {
		return
	}
	if depth > maxTables {
		b.loss.Add(b.format+".depth", diag.Omitted, diag.Location{}, "tables nested more than 32 deep are left out")
		return
	}
	total := textWidth
	switch {
	case t.Width > 0:
		total = min(t.Width, 31680)
	case t.Percent > 0:
		total = textWidth * min(t.Percent, 10000) / 10000
	}
	widths := make([]int, columns)
	known, unknown := 0, 0
	for i := range widths {
		if i < len(t.Widths) && t.Widths[i] > 0 {
			widths[i] = min(t.Widths[i], 31680)
			known += widths[i]
		} else {
			unknown++
		}
	}
	for i := range widths {
		if widths[i] == 0 {
			widths[i] = max((total-known)/unknown, 360)
		}
	}
	w.WriteString("<w:tbl><w:tblPr>")
	grid := t.Border.Width > 0
	if grid {
		el(w, "tblStyle", "val", "TableGrid")
	}
	switch {
	case t.Width > 0:
		el(w, "tblW", "w", num(total), "type", "dxa")
	case t.Percent > 0:
		el(w, "tblW", "w", num(t.Percent/2), "type", "pct")
	default:
		el(w, "tblW", "w", "0", "type", "auto")
	}
	if t.Align == "center" || t.Align == "right" {
		el(w, "jc", "val", t.Align)
	}
	if grid {
		wrap(w, "tblBorders", func() {
			for _, side := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
				border(w, side, t.Border)
			}
		})
	} else {
		w.WriteString(`<w:tblCellMar><w:left w:w="108" w:type="dxa"/><w:right w:w="108" w:type="dxa"/></w:tblCellMar>`)
	}
	w.WriteString("</w:tblPr><w:tblGrid>")
	for _, v := range widths {
		el(w, "gridCol", "w", num(v))
	}
	w.WriteString("</w:tblGrid>")
	// spans holds, by first column, the cells that reach into further rows.
	type span struct{ rows, cols int }
	spans := map[int]*span{}
	for ri, r := range t.Rows {
		w.WriteString("<w:tr>")
		cells := slices.Clone(r.Cells)
		slices.SortStableFunc(cells, func(a, b *flow.Cell) int { return a.Column - b.Column })
		width := func(col, n int) string {
			sum := 0
			for i := col; i < col+n && i < len(widths); i++ {
				sum += widths[i]
			}
			return num(sum)
		}
		// A row far shorter than the table says how many columns it leaves
		// empty (ECMA-376 Part 1, 17.4.14). Cells to fill them would cost the
		// rows times the columns.
		end := 1
		if len(cells) > 0 {
			last := cells[len(cells)-1]
			end = max(end, last.Column+max(last.ColSpan, 1))
		}
		for col, s := range spans {
			end = max(end, col+s.cols)
		}
		if columns-end <= maxFilled {
			end = columns
		}
		if r.Header || end < columns {
			w.WriteString("<w:trPr>")
			if end < columns {
				el(w, "gridAfter", "val", num(columns-end))
			}
			if r.Header {
				w.WriteString("<w:tblHeader/>")
			}
			w.WriteString("</w:trPr>")
		}
		for col, i := 0, 0; col < end; {
			for i < len(cells) && cells[i].Column < col {
				i++
			}
			if s := spans[col]; s != nil {
				w.WriteString("<w:tc><w:tcPr>")
				el(w, "tcW", "w", width(col, s.cols), "type", "dxa")
				if s.cols > 1 {
					el(w, "gridSpan", "val", num(s.cols))
				}
				w.WriteString("<w:vMerge/></w:tcPr><w:p/></w:tc>")
				if s.rows--; s.rows == 0 {
					delete(spans, col)
				}
				col += s.cols
				continue
			}
			if i >= len(cells) || cells[i].Column > col {
				w.WriteString("<w:tc><w:p/></w:tc>")
				col++
				continue
			}
			c := cells[i]
			cols := min(max(c.ColSpan, 1), columns-col)
			for k := col + 1; k < col+cols; k++ {
				if spans[k] != nil {
					cols = k - col
				}
			}
			rows := min(max(c.RowSpan, 1), len(t.Rows)-ri)
			if rows > 1 {
				spans[col] = &span{rows - 1, cols}
			}
			w.WriteString("<w:tc><w:tcPr>")
			el(w, "tcW", "w", width(col, cols), "type", "dxa")
			if cols > 1 {
				el(w, "gridSpan", "val", num(cols))
			}
			if rows > 1 {
				el(w, "vMerge", "val", "restart")
			}
			wrap(w, "tcBorders", func() {
				for _, side := range []string{"top", "left", "bottom", "right"} {
					border(w, side, c.Border)
				}
			})
			if c.Fill != "" {
				el(w, "shd", "val", "clear", "color", "auto", "fill", c.Fill)
			}
			if c.Padding > 0 {
				w.WriteString("<w:tcMar>")
				for _, side := range []string{"top", "left", "bottom", "right"} {
					el(w, side, "w", num(min(c.Padding, 31680)), "type", "dxa")
				}
				w.WriteString("</w:tcMar>")
			}
			switch c.VAlign {
			case "top", "center", "bottom":
				el(w, "vAlign", "val", c.VAlign)
			}
			w.WriteString("</w:tcPr>")
			b.blocks(w, c.Blocks, depth)
			if n := len(c.Blocks); n == 0 || c.Blocks[n-1].Kind == flow.Table {
				w.WriteString("<w:p/>")
			}
			w.WriteString("</w:tc>")
			col += cols
		}
		w.WriteString("</w:tr>")
	}
	w.WriteString("</w:tbl>")
}
