package rtfdoc

import (
	"slices"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/rtfread"
	"recursiveai.org/go/onedocument/markup"
)

// flowContext is where blocks are being written.
type flowContext struct {
	depth   int  // in tables
	section bool // \sect ends the last paragraph
}

// maxDepth is the deepest tables are written, and maxBoxDepth the deepest text
// boxes; further ones are left out.
const (
	maxDepth    = 16
	maxBoxDepth = 32
)

func (e *exporter) blocks(blocks []document.Block, c flowContext) {
	open := &fieldStack{e: e}
	for i, b := range blocks {
		if e.stop.Stopped() {
			return
		}
		last := i == len(blocks)-1
		switch v := b.(type) {
		case document.Paragraph:
			e.paragraph(v, c.depth, open)
			switch {
			case last && c.depth > 0:
				open.closeAll()
				if c.depth == 1 {
					e.w.Word("cell")
				} else {
					e.w.Word("nestcell")
				}
			case last && c.section && v.Text() != "":
				open.closeAll()
			default:
				e.w.Word("par")
			}
			e.w.Newline()
		case document.Table:
			open.closeAll()
			if c.depth >= maxDepth {
				e.lose("rtf.table-depth", diag.Omitted, "tables nested too deeply are left out")
				continue
			}
			e.table(v, c.depth+1)
		}
	}
	open.closeAll()
}

// fieldStack holds the groups of the fields open in a story or cell.
type fieldStack struct {
	e      *exporter
	result []bool // for each open field: whether its result is being written
}

func (f *fieldStack) begin(locked, dirty bool) {
	w := f.e.w
	w.OpenGroup()
	w.Word("field")
	if locked {
		w.Word("fldlock")
	}
	if dirty {
		w.Word("flddirty")
	}
	w.OpenDestination("fldinst")
	w.OpenGroup()
	f.result = append(f.result, false)
}

func (f *fieldStack) separate() {
	if n := len(f.result); n > 0 && !f.result[n-1] {
		f.result[n-1] = true
		w := f.e.w
		w.CloseGroup()
		w.CloseGroup()
		w.OpenGroup()
		w.Word("fldrslt")
		w.OpenGroup()
	}
}

func (f *fieldStack) end() {
	if len(f.result) == 0 {
		return
	}
	f.separate()
	f.result = f.result[:len(f.result)-1]
	w := f.e.w
	w.CloseGroup()
	w.CloseGroup()
	w.CloseGroup()
}

func (f *fieldStack) closeAll() {
	for len(f.result) > 0 {
		f.end()
	}
}

// wrapper is what stands around a run in its paragraph.
type wrapper struct {
	link              string // the instruction of a hyperlink or simple field
	inserted, deleted bool
	insAuthor         string
	delAuthor         string
	insDate, delDate  string
}

func (e *exporter) wrapperOf(r document.Run, p document.Paragraph) wrapper {
	var x wrapper
	if r.IsZero() {
		return x
	}
	if h, ok := r.Hyperlink(); ok {
		quote := func(s string) string { return `"` + strings.ReplaceAll(s, `"`, "%22") + `"` }
		x.link = "HYPERLINK"
		if h.URL != "" {
			x.link += " " + quote(h.URL)
		}
		if h.Anchor != "" {
			x.link += ` \l ` + quote(h.Anchor)
		}
	}
	stop := p.Node()
	attr := func(n markup.Node, name string) string {
		v, _ := n.Attr(nsW, name)
		return v
	}
	for n := r.Node().Parent(); !n.IsZero() && n != stop; n = n.Parent() {
		switch {
		case n.Is(nsW, "ins") || n.Is(nsW, "moveTo"):
			x.inserted, x.insAuthor, x.insDate = true, attr(n, "author"), attr(n, "date")
		case n.Is(nsW, "del") || n.Is(nsW, "moveFrom"):
			x.deleted, x.delAuthor, x.delDate = true, attr(n, "author"), attr(n, "date")
		case n.Is(nsW, "fldSimple"):
			x.link = strings.TrimSpace(attr(n, "instr"))
		}
	}
	return x
}

func (e *exporter) author(name string) int {
	if name == "" || name == "Unknown" {
		return 0
	}
	if i, ok := e.authorIndex[name]; ok {
		return i
	}
	if len(e.authors) >= 30_000 {
		return 0
	}
	e.authorIndex[name] = len(e.authors)
	e.authors = append(e.authors, strings.ReplaceAll(name, ";", ","))
	return len(e.authors) - 1
}

// dttm packs a time as RTF's revision marks do (RTF 1.9.1, "Revision
// Marks").
func dttm(s string) (int, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t, err = time.Parse("2006-01-02T15:04:05", s)
	}
	if err != nil || t.Year() < 1900 || t.Year() > 2411 {
		return 0, false
	}
	v := uint32(t.Minute()) | uint32(t.Hour())<<6 | uint32(t.Day())<<11 | uint32(t.Month())<<16 |
		uint32(t.Year()-1900)<<20 | uint32(t.Weekday())<<29
	return int(int32(v)), true
}

func (e *exporter) revisionWords(x wrapper) {
	if x.inserted {
		e.w.Word("revised")
		e.w.WordParam("revauth", e.author(x.insAuthor))
		if d, ok := dttm(x.insDate); ok {
			e.w.WordParam("revdttm", d)
		}
	}
	if x.deleted {
		e.w.Word("deleted")
		e.w.WordParam("revauthdel", e.author(x.delAuthor))
		if d, ok := dttm(x.delDate); ok {
			e.w.WordParam("revdttmdel", d)
		}
	}
}

func (e *exporter) paragraph(p document.Paragraph, depth int, fields *fieldStack) {
	w := e.w
	f := p.Format()
	w.Word("pard")
	w.Word("plain")
	if n, ok := e.styleNumber[f.StyleID]; ok {
		w.WordParam("s", n)
	}
	if depth > 0 {
		w.Word("intbl")
		w.WordParam("itap", depth)
	}
	e.paragraphWords(f)
	if l, ok := p.ListLabel(); ok {
		n, ok := e.listNumber[l.NumID]
		if !ok {
			e.lists = append(e.lists, l.NumID)
			n = len(e.lists)
			e.listNumber[l.NumID] = n
		}
		w.WordParam("ls", n)
		w.WordParam("ilvl", l.Level)
	}

	marks := e.marks[p]
	offset := 0
	var (
		cur     document.Run
		inRun   bool
		wrapped wrapper
	)
	closeRun := func() {
		if inRun {
			w.CloseGroup()
			inRun = false
		}
	}
	leave := func() {
		closeRun()
		if wrapped.link != "" {
			fields.end()
		}
		wrapped = wrapper{}
	}
	flush := func(upTo int) {
		for len(marks) > 0 && marks[0].offset <= upTo {
			closeRun()
			w.OpenDestination(marks[0].word)
			w.Text(marks[0].arg)
			w.CloseGroup()
			marks = marks[1:]
		}
	}
	open := func(r document.Run) {
		if inRun && r == cur {
			return
		}
		closeRun()
		if x := e.wrapperOf(r, p); x != wrapped {
			if x.link != wrapped.link {
				leave()
				if x.link != "" {
					fields.begin(false, false)
					w.Text(x.link)
					fields.separate()
				}
			}
			wrapped = x
		}
		w.OpenGroup()
		e.runWords(r.Format())
		e.revisionWords(wrapped)
		cur, inRun = r, true
	}
	text := func(r document.Run, s string) {
		// A mark inside the text splits it.
		var runes []rune
		if len(marks) > 0 {
			runes = []rune(s)
		}
		// done counts the characters written; offset moves past the whole
		// item after it.
		done := 0
		for len(marks) > 0 {
			n := marks[0].offset - offset
			if wrapped.deleted || n <= done || n >= len(runes) {
				break
			}
			open(r)
			w.Text(string(runes[done:n]))
			done = n
			flush(offset + done)
		}
		open(r)
		if done > 0 {
			s = string(runes[done:])
		}
		w.Text(s)
	}
	for r, it := range p.ItemsWithDeletions() {
		if it.Kind != document.FieldInstructionItem {
			flush(offset)
		}
		switch it.Kind {
		case document.TextItem:
			text(r, it.Text)
		case document.TabItem, document.PositionalTabItem:
			open(r)
			w.Word("tab")
		case document.LineBreakItem:
			open(r)
			w.Word("line")
		case document.PageBreakItem:
			open(r)
			w.Word("page")
		case document.ColumnBreakItem:
			open(r)
			w.Word("column")
		case document.NoBreakHyphenItem:
			open(r)
			w.Symbol('_')
		case document.SoftHyphenItem:
			open(r)
			w.Symbol('-')
		case document.SymbolItem:
			closeRun()
			w.OpenGroup()
			e.runWords(r.Format())
			if name := it.Font(); name != "" {
				w.WordParam("f", e.font(name))
			}
			w.Text(it.Text)
			w.CloseGroup()
		case document.PageNumberItem:
			open(r)
			w.Word("chpgn")
		case document.FieldBeginItem:
			closeRun()
			n := it.Node()
			locked, _ := n.Attr(nsW, "fldLock")
			dirty, _ := n.Attr(nsW, "dirty")
			fields.begin(isOn(locked), isOn(dirty))
		case document.FieldInstructionItem:
			open(r)
			w.Text(it.Text)
		case document.FieldSeparateItem:
			closeRun()
			fields.separate()
		case document.FieldEndItem:
			closeRun()
			fields.end()
		case document.DrawingItem:
			closeRun()
			if g, ok := it.Drawing(); ok {
				e.drawing(g)
			}
		case document.VMLItem:
			closeRun()
			e.vml(it)
		case document.MathItem:
			leave()
			e.math(it.Node())
		case document.FootnoteReferenceItem, document.EndnoteReferenceItem:
			k := 0
			if it.Kind == document.EndnoteReferenceItem {
				k = 1
			}
			closeRun()
			e.note(k, it.ID())
		case document.NoteMarkItem:
			closeRun()
			w.OpenGroup()
			w.Word("super")
			w.Word("chftn")
			w.CloseGroup()
		case document.CommentReferenceItem:
			closeRun()
			e.comment(it.ID())
		}
		// Positions count the text as it reads, without what was deleted.
		if !wrapped.deleted {
			offset += it.Len()
		}
	}
	leave()
	flush(int(^uint(0) >> 1))
	// The paragraph mark's own formatting, which \par takes.
	e.runWords(p.MarkFormat())
}

func isOn(v string) bool { return v == "1" || v == "true" || v == "on" }

func (e *exporter) note(kind, id int) {
	s := e.notes[[2]int{kind, id}]
	if s == nil {
		return
	}
	// A note that refers to itself is written once.
	delete(e.notes, [2]int{kind, id})
	defer func() { e.notes[[2]int{kind, id}] = s }()
	w := e.w
	w.OpenGroup()
	w.Word("super")
	w.Word("chftn")
	w.CloseGroup()
	w.OpenGroup()
	w.Word("footnote")
	if kind == 1 {
		w.Word("ftnalt")
	}
	e.blocks(slices.Collect(s.Blocks()), flowContext{})
	w.CloseGroup()
}

func (e *exporter) comment(id int) {
	c := e.comments[id]
	if c == nil {
		return
	}
	delete(e.comments, id)
	info := c.Info()
	w := e.w
	w.OpenDestination("atnid")
	w.Text(info.Initials)
	w.CloseGroup()
	w.OpenDestination("atnauthor")
	w.Text(info.Author)
	w.CloseGroup()
	w.Word("chatn")
	w.OpenDestination("annotation")
	w.OpenDestination("atnref")
	w.Text(num(id))
	w.CloseGroup()
	if !info.Date.IsZero() {
		if d, ok := dttm(info.Date.Format(time.RFC3339)); ok {
			w.OpenDestination("atndate")
			w.Text(num(d))
			w.CloseGroup()
		}
	}
	e.blocks(slices.Collect(c.Story().Blocks()), flowContext{})
	w.CloseGroup()
	if c.Done() {
		e.lose("rtf.comment-state", diag.Omitted, "that a comment is resolved is left out")
	}
}

func (e *exporter) math(n markup.Node) {
	w := e.w
	w.OpenGroup()
	w.Word("mmath")
	e.mathNode(n, 0, true)
	w.CloseGroup()
}

func (e *exporter) mathNode(n markup.Node, depth int, top bool) {
	if depth > 64 {
		return
	}
	name := n.Name()
	if name.Space != nsM {
		return
	}
	word, ok := rtfread.MathWord(name.Local)
	if !ok {
		return
	}
	w := e.w
	if top {
		w.OpenDestination(word)
	} else {
		w.OpenGroup()
		w.Word(word)
	}
	if v, ok := n.Attr(nsM, "val"); ok {
		w.Text(v)
	}
	for c := range n.Elements() {
		if name.Local == "r" && c.Is(nsM, "t") {
			w.Text(c.Text())
			continue
		}
		e.mathNode(c, depth+1, false)
	}
	w.CloseGroup()
}
