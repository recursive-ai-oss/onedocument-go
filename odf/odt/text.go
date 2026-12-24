package odt

import (
	"bytes"
	"maps"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/odf"
)

// block is one paragraph or table of a story. Paragraphs are written only when
// the story is complete, since a section break belongs to the paragraph before
// the content that asks for it.
type block struct {
	table string // the whole element, for a table
	paraBlock
	content, mark, sectPr string
}

type paraBlock struct {
	style, numPr, before, after string
}

// story is the content of one WordprocessingML story being written.
type story struct {
	r      *reader
	part   *part
	blocks []*block
	// sections is set for the body, where master pages start sections.
	sections *sections
	final    string // the properties of the last section
	// The tracked insertions and format changes that are open, which may
	// run across paragraphs.
	inserting, formatting []string
	breakBefore           bool
	// The deletions already written out.
	shown map[*change]bool
}

// show reports whether the content of a deletion is still to be written. One
// mark stands for one deleted place (Part 3, 5.5.2): a file that names a
// region again would have all its content written again.
func (s *story) show(c *change) bool {
	if s.shown[c] {
		s.r.defect("repeated-change", "a deletion is marked at more than one place")
		return false
	}
	if s.shown == nil {
		s.shown = map[*change]bool{}
	}
	s.shown[c] = true
	return true
}

func (s *story) String() string {
	var b strings.Builder
	n := 0
	for _, k := range s.blocks {
		n += len(k.table) + len(k.content) + len(k.mark) + len(k.sectPr) + len(k.style) + len(k.before) + len(k.numPr) + len(k.after) + 64
	}
	b.Grow(n)
	for _, k := range s.blocks {
		if k.table != "" {
			b.WriteString(k.table)
			continue
		}
		b.WriteString("<w:p>")
		var mark string
		if k.mark != "" {
			mark = "<w:rPr>" + k.mark + "</w:rPr>"
		}
		var style string
		if k.style != "" {
			style = element("w:pStyle", "w:val", k.style)
		}
		if ppr := style + k.before + k.numPr + k.after + mark + k.sectPr; ppr != "" {
			b.WriteString("<w:pPr>" + ppr + "</w:pPr>")
		}
		b.WriteString(k.content)
		b.WriteString("</w:p>")
	}
	return b.String()
}

// ended completes a story that must hold a paragraph at its end, as a cell, a
// note and a header must.
func (s *story) ended() string {
	if len(s.blocks) == 0 || s.blocks[len(s.blocks)-1].table != "" {
		s.blocks = append(s.blocks, &block{})
	}
	return s.String()
}

// runState is the character formatting at a place in a paragraph.
type runState struct {
	base   props // what the paragraph style gives
	style  string
	styled props // what the character style sets
	direct props
	memo   *runMemo // of what follows from the above, when not nil
}

// runMemo keeps what has been worked out from a runState, which many places of
// a text share.
type runMemo struct {
	done  bool
	props string // runProps of the direct formatting, toggles laid in
	rpr   string // the whole element, with no tracked change
	spans map[styleRef]runState
}

func (st runState) effective() props {
	out := maps.Clone(st.base)
	maps.Copy(out, st.styled)
	maps.Copy(out, st.direct)
	return out
}

// direct lays the text properties of an automatic style over the state.
func (st *runState) add(n markup.Node) {
	if n.IsZero() {
		return
	}
	eff := st.effective()
	eff.add(n)
	set := props{}
	set.add(n)
	d := maps.Clone(st.direct)
	for k := range set {
		d[k] = eff[k]
	}
	if d["fo:font-family"] != "" && set["style:font-name"] == "" {
		delete(d, "style:font-name")
	}
	st.direct, st.memo = d, &runMemo{}
}

// runProps is [runProps] of the direct formatting of the state, to which the
// toggles of a character style are added.
func (r *reader) runProps(st runState) string {
	if m := st.memo; m != nil && m.done {
		return m.props
	}
	direct := st.direct
	if st.style != "" {
		direct = maps.Clone(direct)
		for _, k := range toggles {
			if v, ok := st.styled[k]; ok && st.base[k] != "" && direct[k] == "" {
				direct[k] = v
			}
		}
	}
	out := runProps(direct, r.faces)
	if m := st.memo; m != nil {
		m.done, m.props, m.rpr = true, out, rprElement(st.style, out, "")
	}
	return out
}

// rpr is the run properties element of the state.
func (r *reader) rpr(st runState, change string) string {
	props := r.runProps(st)
	if change == "" && st.memo != nil {
		return st.memo.rpr
	}
	return rprElement(st.style, props, change)
}

func rprElement(style, props, change string) string {
	out := ""
	if style != "" {
		out = element("w:rStyle", "w:val", style)
	}
	out += props + change
	if out == "" {
		return ""
	}
	return "<w:rPr>" + out + "</w:rPr>"
}

// spanState is the state inside a span of the style name.
func (r *reader) spanState(st runState, name string, master bool) runState {
	key := styleRef{"text", name, master}
	if st.memo != nil {
		if known, ok := st.memo.spans[key]; ok {
			return known
		}
	}
	child := st
	child.memo = &runMemo{}
	named, auto := r.resolveStyle("text", name, master)
	if len(named) > 0 {
		eff := st.effective()
		set := props{}
		r.styleProps(named, eff, nil)
		r.styleProps(named, set, nil)
		for k := range set {
			set[k] = eff[k]
		}
		child.direct = maps.Clone(st.direct)
		if st.style != "" {
			// Only one character style applies to a run.
			for k, v := range st.styled {
				if _, ok := child.direct[k]; !ok {
					child.direct[k] = v
				}
			}
		}
		for k, v := range set {
			delete(child.direct, k)
			if strings.Contains(k, "font-size") {
				child.direct[k] = v
			}
		}
		child.style, child.styled = r.ids[named[0].Node], set
	}
	if auto != nil {
		child.add(auto.Node.Child(odf.NSStyle, "text-properties"))
	}
	if m := st.memo; m != nil {
		if m.spans == nil {
			m.spans = map[styleRef]runState{}
		}
		m.spans[key] = child
	}
	return child
}

// wrapper is a tracked insertion or deletion around runs.
type wrapper struct {
	name   string // "w:ins" or "w:del"
	change *change
}

// buffers hold what is being written of one paragraph.
type buffers struct {
	out bytes.Buffer
	// The children of the run being gathered and the text not yet written as
	// one of them.
	children, text bytes.Buffer
}

func (s *story) newInline(p paraBlock) *inline {
	var b *buffers
	if n := len(s.r.free); n > 0 {
		b, s.r.free = s.r.free[n-1], s.r.free[:n-1]
	} else {
		b = &buffers{}
	}
	return &inline{s: s, p: p, buffers: b}
}

// release gives the buffers to the next paragraph.
func (w *inline) release() {
	w.out.Reset()
	w.children.Reset()
	w.text.Reset()
	w.s.r.free = append(w.s.r.free, w.buffers)
	w.buffers = nil
}

// inline writes the content of one paragraph.
type inline struct {
	s *story
	*buffers
	rpr  string  // the properties of the run being gathered
	wrap wrapper // of the run being gathered
	open wrapper // the element written and not yet closed
	// White space collapses (Part 3, 6.1.2): a space waits until something
	// follows it.
	space   bool
	spaceIn runState
	spaceAs wrapper
	started bool
	// deleted is set while the content of a deletion is written.
	deleted *change
	// The paragraph this one is, and its mark.
	p    paraBlock
	mark string
}

func (w *inline) wrapping() wrapper {
	if w.deleted != nil {
		return wrapper{"w:del", w.deleted}
	}
	if n := len(w.s.inserting); n > 0 {
		return wrapper{"w:ins", w.s.r.changes[w.s.inserting[n-1]]}
	}
	return wrapper{}
}

func (w *inline) rprOf(st runState) string {
	change := ""
	if n := len(w.s.formatting); n > 0 && w.deleted == nil {
		c := w.s.r.changes[w.s.formatting[n-1]]
		x := xw{}
		x.open("w:rPrChange", w.s.r.stamp(c)...)
		change = x.String() + "<w:rPr/></w:rPrChange>"
	}
	return w.s.r.rpr(st, change)
}

func (w *inline) flushText() {
	if w.text.Len() == 0 {
		return
	}
	name := "w:t"
	if w.wrap.name == "w:del" {
		name = "w:delText"
	}
	w.children.WriteByte('<')
	w.children.WriteString(name)
	w.children.WriteString(` xml:space="preserve">`)
	w.children.WriteString(markup.Escape(w.text.String()))
	w.children.WriteString("</")
	w.children.WriteString(name)
	w.children.WriteByte('>')
	w.text.Reset()
}

func (w *inline) flushRun() {
	w.flushText()
	if w.children.Len() == 0 {
		return
	}
	if w.open != w.wrap {
		w.close()
		if w.wrap.name != "" {
			x := xw{}
			x.open(w.wrap.name, w.s.r.stamp(w.wrap.change)...)
			w.out.WriteString(x.String())
			w.open = w.wrap
		}
	}
	w.out.WriteString("<w:r>")
	w.out.WriteString(w.rpr)
	w.out.Write(w.children.Bytes())
	w.out.WriteString("</w:r>")
	w.children.Reset()
}

func (w *inline) close() {
	if w.open.name != "" {
		w.out.WriteString("</" + w.open.name + ">")
		w.open = wrapper{}
	}
}

// boundary ends the run and any tracked change element, so that markup that
// may not stand inside them can follow.
func (w *inline) boundary() {
	w.flushRun()
	w.close()
}

// run starts or continues a run of the given formatting.
func (w *inline) run(rpr string, wrap wrapper) {
	if w.rpr != rpr || w.wrap != wrap {
		w.flushRun()
		w.rpr, w.wrap = rpr, wrap
	}
}

func (w *inline) flushSpace() {
	if !w.space {
		return
	}
	w.space = false
	w.run(w.rprOf(w.spaceIn), w.spaceAs)
	w.text.WriteByte(' ')
}

// content prepares for something that is not collapsible white space.
func (w *inline) content(st runState) {
	w.flushSpace()
	w.started = true
	w.run(w.rprOf(st), w.wrapping())
}

// child adds an element to the run.
func (w *inline) child(st runState, xml string) {
	w.content(st)
	w.flushText()
	w.children.WriteString(xml)
}

func (w *inline) literal(st runState, s string) {
	for len(s) > 0 {
		i := strings.IndexAny(s, " \t\r\n")
		if i < 0 {
			i = len(s)
		}
		if i > 0 {
			w.content(st)
			w.text.WriteString(s[:i])
			s = s[i:]
			continue
		}
		if w.started && !w.space {
			w.space, w.spaceIn, w.spaceAs = true, st, w.wrapping()
		}
		s = s[1:]
	}
}

// emit closes the paragraph being written and adds it to the story.
func (w *inline) emit() *block {
	w.boundary()
	b := &block{paraBlock: w.p, content: w.out.String(), mark: w.mark}
	w.s.blocks = append(w.s.blocks, b)
	w.out.Reset()
	return b
}

// walk writes the mixed content of a paragraph or span.
func (w *inline) walk(n markup.Node, st runState, depth int) error {
	for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
		switch c.Kind() {
		case markup.TextNode, markup.CDATANode:
			text := c.Text()
			if err := w.s.r.grow(len(text) + 16); err != nil {
				return err
			}
			w.literal(st, text)
		case markup.ElementNode:
			if err := w.element(c, st, depth+1); err != nil {
				return err
			}
		}
	}
	return nil
}

var fieldElements = map[string]string{
	"page-number": "PAGE", "page-count": "NUMPAGES", "date": "DATE", "time": "TIME", "title": "TITLE",
	"subject": "SUBJECT", "author-name": "AUTHOR", "author-initials": "USERINITIALS", "keywords": "KEYWORDS",
	"description": "COMMENTS", "file-name": "FILENAME", "bookmark-ref": "REF", "reference-ref": "REF",
	"note-ref": "NOTEREF", "sequence": "SEQ",
}

// instruction is the field instruction an OpenDocument field element stands
// for, "" when Word has none.
func instruction(n markup.Node) string {
	code := fieldElements[n.LocalName()]
	switch code {
	case "REF", "NOTEREF":
		name := attr(n, odf.NSText, "ref-name")
		if name == "" || strings.ContainsAny(name, ` "\`) {
			return ""
		}
		if attr(n, odf.NSText, "reference-format") == "page" {
			code = "PAGEREF"
		}
		return code + " " + name + ` \h`
	case "SEQ":
		name := attr(n, odf.NSText, "name")
		if name == "" || strings.ContainsAny(name, ` "\`) {
			return ""
		}
		return "SEQ " + name
	}
	return code
}

func (w *inline) element(n markup.Node, st runState, depth int) error {
	r := w.s.r
	space, local := n.NamespaceURI(), n.LocalName()
	switch space {
	case odf.NSText:
	case odf.NSOffice:
		switch local {
		case "annotation":
			return w.annotation(n, st)
		case "annotation-end":
			if name := attr(n, odf.NSOffice, "name"); r.lists.comment[name] != "" {
				w.flushSpace()
				w.boundary()
				id := r.lists.comment[name]
				w.out.WriteString(element("w:commentRangeEnd", "w:id", id))
				w.out.WriteString("<w:r>" + element("w:commentReference", "w:id", id) + "</w:r>")
				delete(r.lists.comment, name)
			}
			return nil
		}
		r.lose("unmapped-markup."+local, "an element with no counterpart was left out")
		return nil
	case odf.NSDraw:
		return w.drawing(n, st, depth)
	default:
		r.lose("unmapped-markup."+local, "an element with no counterpart was left out")
		return nil
	}
	switch local {
	case "span":
		return w.walk(n, r.spanState(st, attr(n, odf.NSText, "style-name"), w.s.part.master), depth)
	case "s":
		count := 1
		if v := attr(n, odf.NSText, "c"); v != "" {
			count, _ = strconv.Atoi(v)
		}
		count = max(0, min(count, maxSpaces+1))
		if r.spaces += count; r.spaces > maxSpaces {
			return limitText(r)
		}
		if count > 0 {
			w.content(st)
			w.text.WriteString(strings.Repeat(" ", count))
		}
	case "tab":
		w.child(st, "<w:tab/>")
	case "line-break":
		w.child(st, "<w:br/>")
	case "a":
		href := attr(n, odf.NSXLink, "href")
		if href == "" {
			return w.walk(n, st, depth)
		}
		w.flushSpace()
		w.boundary()
		if anchor, ok := strings.CutPrefix(href, "#"); ok {
			x := xw{}
			x.open("w:hyperlink", "w:anchor", anchor)
			w.out.WriteString(x.String())
		} else {
			x := xw{}
			x.open("w:hyperlink", "r:id", w.s.part.relate("hyperlink", href, true))
			w.out.WriteString(x.String())
		}
		start := w.out.Len()
		if err := w.walk(n, st, depth); err != nil {
			return err
		}
		w.boundary()
		if start > w.out.Len() {
			return nil
		}
		w.out.WriteString("</w:hyperlink>")
	case "bookmark", "reference-mark", "bookmark-start", "reference-mark-start", "bookmark-end", "reference-mark-end":
		name := attr(n, odf.NSText, "name")
		w.flushSpace()
		w.boundary()
		if !strings.HasSuffix(local, "-end") {
			id := r.id()
			r.lists.bookmark[name] = id
			w.out.WriteString(element("w:bookmarkStart", "w:id", id, "w:name", name))
		}
		if !strings.HasSuffix(local, "-start") {
			if id := r.lists.bookmark[name]; id != "" {
				w.out.WriteString(element("w:bookmarkEnd", "w:id", id))
				delete(r.lists.bookmark, name)
			}
		}
	case "note":
		return w.note(n, st)
	case "change-start", "change-end", "change":
		return w.trackedMark(n, local)
	case "soft-page-break":
	case "ruby":
		r.lose("ruby", "the ruby text was left out")
		return w.walk(n.Child(odf.NSText, "ruby-base"), st, depth)
	case "alphabetical-index-mark", "alphabetical-index-mark-start", "alphabetical-index-mark-end", "toc-mark",
		"toc-mark-start", "toc-mark-end", "user-index-mark", "user-index-mark-start", "user-index-mark-end":
		r.lose("index-marks", "index marks were left out")
	default:
		instr := instruction(n)
		if instr == "" {
			return w.walk(n, st, depth)
		}
		w.flushSpace()
		w.boundary()
		x := xw{}
		x.open("w:fldSimple", "w:instr", instr)
		w.out.WriteString(x.String())
		if err := w.walk(n, st, depth); err != nil {
			return err
		}
		w.boundary()
		w.out.WriteString("</w:fldSimple>")
	}
	return nil
}

func (w *inline) annotation(n markup.Node, st runState) error {
	r := w.s.r
	w.flushSpace()
	w.boundary()
	id := strconv.Itoa(len(r.comments))
	r.comments = append(r.comments, "")
	body := r.newStory(r.notePart("comments"))
	author := n.Child(odf.NSDC, "creator").Text()
	if err := body.blocksOf(n, nil, 0); err != nil {
		return err
	}
	x := xw{}
	attrs := []string{"w:id", id, "w:author", author}
	if date := dateTime(n.Child(odf.NSDC, "date").Text()); date != "" {
		attrs = append(attrs, "w:date", date)
	}
	x.open("w:comment", attrs...)
	i, _ := strconv.Atoi(id)
	r.comments[i] = x.String() + body.ended() + "</w:comment>"
	if name := attr(n, odf.NSOffice, "name"); name != "" && r.ends[name] {
		r.lists.comment[name] = id
		w.out.WriteString(element("w:commentRangeStart", "w:id", id))
		return nil
	}
	w.out.WriteString("<w:r>" + element("w:commentReference", "w:id", id) + "</w:r>")
	return nil
}

func (w *inline) note(n markup.Node, st runState) error {
	r := w.s.r
	kind := "footnote"
	if attr(n, odf.NSText, "note-class") == "endnote" {
		kind = "endnote"
	}
	list := &r.footnotes
	if kind == "endnote" {
		list = &r.endnotes
	}
	i := len(*list)
	*list = append(*list, "")
	id := strconv.Itoa(i + 1)
	body := r.newStory(r.notePart(kind + "s"))
	if err := body.blocksOf(n.Child(odf.NSText, "note-body"), nil, 0); err != nil {
		return err
	}
	if len(body.blocks) == 0 || body.blocks[0].table != "" {
		body.blocks = append([]*block{{}}, body.blocks...)
	}
	mark := `<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr><w:` + kind + `Ref/></w:r>`
	body.blocks[0].content = mark + body.blocks[0].content
	(*list)[i] = "<w:" + kind + ` w:id="` + id + `">` + body.ended() + "</w:" + kind + ">"
	w.flushSpace()
	w.content(st)
	w.boundary()
	w.out.WriteString(`<w:r><w:rPr><w:vertAlign w:val="superscript"/></w:rPr>` + element("w:"+kind+"Reference", "w:id", id) + "</w:r>")
	return nil
}

func (w *inline) trackedMark(n markup.Node, local string) error {
	r := w.s.r
	id := attr(n, odf.NSText, "change-id")
	c := r.changes[id]
	if c == nil {
		r.defect("unknown-change", "a change mark names no tracked change")
		return nil
	}
	switch local {
	case "change-start":
		switch c.kind {
		case "insertion":
			w.flushSpace()
			w.s.inserting = append(w.s.inserting, id)
		case "format-change":
			w.flushSpace()
			w.s.formatting = append(w.s.formatting, id)
		}
	case "change-end":
		w.flushSpace()
		same := func(x string) bool { return x == id }
		w.s.inserting = deleteFunc(w.s.inserting, same)
		w.s.formatting = deleteFunc(w.s.formatting, same)
	case "change":
		if c.kind == "deletion" && w.deleted == nil {
			return w.deletion(c)
		}
	}
	return nil
}

func deleteFunc(list []string, f func(string) bool) []string {
	var out []string
	for _, v := range list {
		if !f(v) {
			out = append(out, v)
		}
	}
	return out
}

// paragraphs returns the paragraphs of the content of a deletion.
func (r *reader) paragraphs(content []markup.Node) []markup.Node {
	var out []markup.Node
	var add func(n markup.Node, depth int)
	add = func(n markup.Node, depth int) {
		switch {
		case n.Is(odf.NSText, "p"), n.Is(odf.NSText, "h"):
			out = append(out, n)
		case depth < 32:
			if n.Is(odf.NSTable, "table") {
				r.approximate("deleted-table", "a deleted table is kept as its paragraphs")
			}
			for c := range n.Elements() {
				add(c, depth+1)
			}
		}
	}
	for _, n := range content {
		add(n, 0)
	}
	return out
}

// deletion writes deleted content at its mark. Its first paragraph runs on from
// the text before the mark and its last into the text after it (Part 3, 5.5.5).
func (w *inline) deletion(c *change) error {
	r := w.s.r
	if !w.s.show(c) {
		return nil
	}
	w.flushSpace()
	paragraphs := r.paragraphs(c.content)
	here, mark := w.p, w.mark
	before, started := w.space, w.started
	for i, p := range paragraphs {
		para, st, err := w.s.paragraphProps(p, nil)
		if err != nil {
			return err
		}
		if i > 0 {
			w.mark = element("w:del", r.stamp(c)...) + mark
			w.emit()
			w.p, w.started = para, false
		}
		w.deleted = c
		err = w.walk(p, st, 0)
		w.flushSpace()
		w.boundary()
		w.deleted = nil
		if err != nil {
			return err
		}
	}
	if len(paragraphs) > 1 {
		w.p, w.mark = here, mark
	}
	w.space, w.started = before, started || w.started
	return nil
}
