package wordml

import (
	"bytes"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

const (
	relBase = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	mimeW   = "application/vnd.openxmlformats-officedocument.wordprocessingml."

	// rootAttrs declares every prefix a converted part may use.
	rootAttrs = ` xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"` +
		` xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"` +
		` xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"` +
		` xmlns:w10="urn:schemas-microsoft-com:office:word"`
)

// part is one part being written.
type part struct {
	name, contentType string
	rels              []opc.Relationship
	ids               map[string]string // relationship type and target to id
}

func (p *part) relate(kind, target string, external bool) string {
	key := kind + " " + target
	if id, ok := p.ids[key]; ok {
		return id
	}
	if p.ids == nil {
		p.ids = map[string]string{}
	}
	id := "rId" + strconv.Itoa(len(p.rels)+1)
	p.ids[key] = id
	p.rels = append(p.rels, opc.Relationship{ID: id, Type: relBase + kind, Target: target, External: external})
	return id
}

type output struct {
	part part
	data []byte
}

// revision is a tracked insertion or deletion around what is being written.
type revision struct {
	deletion     bool
	author, date string
}

type writer struct {
	c    *common.Conversion
	part *part // the part whose relationships are being collected
	main *part

	parts []output

	images    map[string]*picture // by the name of the w:binData
	mediaUsed int

	nextID    int // of annotations in the converted file
	bookmarks map[string]int
	comments  map[string]int
	commented map[string]bool // whose content has been written
	remarks   strings.Builder

	notes     [2]strings.Builder // footnotes, endnotes
	noteCount [2]int
	headers   int
	side      map[string]*part // parts that many places write into
}

func (w *writer) id() string {
	w.nextID++
	return strconv.Itoa(w.nextID - 1)
}

// idFor gives the annotation id of the file one of its own in m.
func (w *writer) idFor(m map[string]int, key string) string {
	v, ok := m[key]
	if !ok {
		v = w.nextID
		w.nextID++
		m[key] = v
	}
	return strconv.Itoa(v)
}

func (w *writer) add(p part, root, body string) {
	data := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n<w:" + root + rootAttrs + ">" + body +
		"</w:" + root + ">"
	w.parts = append(w.parts, output{p, []byte(data)})
}

func convert(c *common.Conversion, root markup.Node) ([]byte, error) {
	w := &writer{c: c, images: map[string]*picture{}, bookmarks: map[string]int{}, comments: map[string]int{},
		commented: map[string]bool{}, side: map[string]*part{}}
	w.collectPictures(root)

	for _, a := range []struct{ name, code, message string }{
		{"macrosPresent", "vba", "macros are not carried over"},
		{"ocxPresent", "objects", "controls are not carried over"},
	} {
		if v, _ := root.Attr(Namespace, a.name); v == "yes" {
			c.Omit(root, a.code, a.message)
		}
	}

	main := part{name: "/word/document.xml", contentType: mimeW + "document.main+xml"}
	var body markup.Node
	var styles, lists, docPr, fonts markup.Node
	for e := range root.Elements() {
		switch {
		case e.Is(Namespace, "body"):
			body = e
		case e.Is(Namespace, "styles"):
			styles = e
		case e.Is(Namespace, "lists"):
			lists = e
		case e.Is(Namespace, "docPr"):
			docPr = e
		case e.Is(Namespace, "fonts"):
			fonts = e
		case e.NamespaceURI() == common.NSOffice:
			if e.LocalName() == "SmartTagType" {
				c.Omit(e, "smartTags", "smart tags are left out; their text is kept")
			}
		case e.Is(Namespace, "docSuppData"):
			c.Omit(e, "vba", "macros are not carried over")
		case e.Is(Namespace, "bgPict"):
			c.Omit(e, "background", "the page background is not carried over")
		case e.Is(Namespace, "shapeDefaults"), e.Is(Namespace, "ocxPresent"), e.NamespaceURI() == nsAux:
		default:
			c.Unmapped(e)
		}
	}

	if body.IsZero() {
		c.Repaired(root, "no-body", "the file has no body")
	}
	w.part, w.main = &main, &main
	s := &story{w: w}
	s.blocks(body, nil)
	s.finish()

	w.settings(&main, docPr)
	w.styles(&main, styles, fonts)
	w.lists(&main, lists)
	w.fontTable(&main, fonts)
	w.noteParts(&main)
	w.add(main, "document", "<w:body>"+s.b.String()+"</w:body>")

	return w.pack(root)
}

// pack puts the parts into a package.
func (w *writer) pack(root markup.Node) ([]byte, error) {
	pkg := opc.New(opc.WithLimits(common.Reopen(w.c.Lim)))
	made := map[string]*opc.Part{}
	for _, o := range w.parts {
		p, err := pkg.Add(o.part.name, o.part.contentType, o.data)
		if err != nil {
			return nil, err
		}
		made[o.part.name] = p
	}
	for _, pic := range w.sortedPictures() {
		if _, err := pkg.Add(pic.part, pic.contentType, pic.data); err != nil {
			return nil, err
		}
	}
	for _, o := range w.parts {
		if len(o.part.rels) == 0 {
			continue
		}
		rels, err := made[o.part.name].Relationships()
		if err != nil {
			return nil, err
		}
		for _, r := range o.part.rels {
			rels.Set(r)
		}
	}
	pkg.Relationships().Add(relBase+"officeDocument", made["/word/document.xml"])
	if err := w.c.Properties(root, pkg); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if _, err := pkg.WriteTo(&out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// story writes a sequence of blocks: the body, a header, a note, a cell.
type story struct {
	w *writer
	b strings.Builder
	// section holds a w:sectPr that stands between blocks, until it is known
	// whether anything follows it.
	section string
	// last is true when the story ends in a paragraph.
	endsInParagraph bool
}

func (s *story) beforeBlock() {
	if s.section != "" {
		s.b.WriteString("<w:p><w:pPr>" + s.section + "</w:pPr></w:p>")
		s.section = ""
	}
}

// finish writes a section break that closes the story.
func (s *story) finish() {
	s.b.WriteString(s.section)
	s.section = ""
}

func (s *story) blocks(n markup.Node, revs []*revision) {
	for e := range n.Elements() {
		s.block(e, revs)
	}
}

func (s *story) block(e markup.Node, revs []*revision) {
	w := s.w
	if w.c.Stop.Stopped() {
		return
	}
	switch e.NamespaceURI() {
	case Namespace:
		switch e.LocalName() {
		case "p":
			s.beforeBlock()
			w.paragraph(&s.b, e, revs)
			s.endsInParagraph = true
		case "tbl":
			s.beforeBlock()
			w.table(&s.b, e, revs)
			s.endsInParagraph = false
		case "sectPr":
			s.beforeBlock()
			s.section = w.sectionProperties(e)
		case "proofErr":
		default:
			w.c.Unmapped(e)
		}
	case nsAux:
		switch e.LocalName() {
		case "sect", "sub-section", "pBdrGroup":
			s.blocks(e, revs)
		}
	case nsAML:
		w.annotation(&s.b, e, revs, func(content markup.Node, revs []*revision) {
			s.blocks(content, revs)
		})
	case nsVML, common.NSOffice, nsVWord:
		w.c.Unmapped(e)
	default:
		w.custom(e)
		s.blocks(e, revs)
	}
}

// custom records an element of another namespace around content: a smart tag
// or an element of a custom schema. What it holds is kept and it is not.
func (w *writer) custom(n markup.Node) {
	if strings.Contains(n.NamespaceURI(), "smarttags") {
		w.c.Omit(n, "smartTags", "smart tags are left out; their text is kept")
	} else {
		w.c.Omit(n, "customXml", "elements of custom schemas are left out; their content is kept")
	}
}

// change writes the attributes that say who made a tracked change.
func (w *writer) change(n markup.Node, author, date string) string {
	var b strings.Builder
	common.Attr(&b, "w:id", w.id())
	common.Attr(&b, "w:author", author)
	if date != "" {
		if t, ok := common.Time(date); ok {
			common.Attr(&b, "w:date", t.Format("2006-01-02T15:04:05Z"))
		} else {
			w.c.Repaired(n, "bad-date", "the date of a change is not a date and is left out")
		}
	}
	return b.String()
}

func amlAttr(n markup.Node, name string) string {
	v, _ := n.Attr(nsAML, name)
	return v
}

func annotationType(n markup.Node) string {
	v, _ := n.Attr(Namespace, "type")
	return v
}

func revisionOf(n markup.Node) *revision {
	return &revision{deletion: annotationType(n) == "Word.Deletion", author: amlAttr(n, "author"),
		date: amlAttr(n, "createdate")}
}

// annotation converts an aml:annotation among content. inside is called with
// what an insertion or a deletion holds.
func (w *writer) annotation(b *strings.Builder, n markup.Node, revs []*revision, inside func(markup.Node, []*revision)) {
	if n.LocalName() != "annotation" {
		w.c.Unmapped(n)
		return
	}
	content := n.Child(nsAML, "content")
	key := amlAttr(n, "id")
	switch kind := annotationType(n); kind {
	case "Word.Insertion", "Word.Deletion":
		if !content.IsZero() {
			inside(content, append(revs[:len(revs):len(revs)], revisionOf(n)))
		}
	case "Word.Bookmark.Start":
		name, _ := n.Attr(Namespace, "name")
		if name == "" {
			w.c.Repaired(n, "bookmark-name", "a bookmark without a name is left out")
			return
		}
		b.WriteString(`<w:bookmarkStart w:id="` + w.idFor(w.bookmarks, key) + `"`)
		common.Attr(b, "w:name", name)
		b.WriteString("/>")
	case "Word.Bookmark.End":
		if _, ok := w.bookmarks[key]; ok {
			b.WriteString(`<w:bookmarkEnd w:id="` + w.idFor(w.bookmarks, key) + `"/>`)
		}
	case "Word.Comment.Start":
		b.WriteString(`<w:commentRangeStart w:id="` + w.idFor(w.comments, key) + `"/>`)
	case "Word.Comment.End":
		b.WriteString(`<w:commentRangeEnd w:id="` + w.idFor(w.comments, key) + `"/>`)
	default:
		w.c.Omit(n, "unmapped", "annotations with no counterpart are left out, such as "+common.Shorten(kind))
	}
}

// comment writes the content of a comment and returns the run that refers to
// it.
func (w *writer) comment(n markup.Node, runProps string) string {
	key := amlAttr(n, "id")
	id := w.idFor(w.comments, key)
	if !w.commented[id] {
		w.commented[id] = true
		main := w.part
		s := &story{w: w}
		p := part{name: "/word/comments.xml", contentType: mimeW + "comments+xml"}
		w.part = w.shared(p)
		s.blocks(n.Child(nsAML, "content"), nil)
		w.part = main
		var at strings.Builder
		common.Attr(&at, "w:id", id)
		common.Attr(&at, "w:author", amlAttr(n, "author"))
		if t, ok := common.Time(amlAttr(n, "createdate")); ok {
			common.Attr(&at, "w:date", t.Format("2006-01-02T15:04:05Z"))
		}
		if v, ok := n.Attr(Namespace, "initials"); ok {
			common.Attr(&at, "w:initials", v)
		}
		if !s.endsInParagraph {
			s.b.WriteString("<w:p/>")
		}
		w.remarks.WriteString("<w:comment" + at.String() + ">" + s.b.String() + "</w:comment>")
	}
	return "<w:r>" + runProps + `<w:commentReference w:id="` + id + `"/></w:r>`
}

func (w *writer) paragraph(b *strings.Builder, n markup.Node, revs []*revision) {
	b.WriteString("<w:p>")
	pPr := n.Child(Namespace, "pPr")
	b.WriteString(w.paragraphProperties(pPr, revs, true))
	in := &inline{w: w, b: b}
	in.content(n, revs)
	in.close()
	b.WriteString("</w:p>")
}

// annotations splits the annotations of a property container into the
// tracked insertion or deletion marks and the tracked formatting change.
func (w *writer) annotations(n markup.Node) (marks []*revision, formatting markup.Node) {
	for e := range n.Elements() {
		if e.NamespaceURI() != nsAML {
			continue
		}
		switch annotationType(e) {
		case "Word.Insertion", "Word.Deletion":
			marks = append(marks, revisionOf(e))
		case "Word.Formatting":
			formatting = e
		default:
			w.c.Omit(e, "formattingRevisions", "tracked changes of numbering are left out")
		}
	}
	return marks, formatting
}

func (w *writer) marks(n markup.Node, revs []*revision) string {
	var b strings.Builder
	for _, deletion := range []bool{false, true} {
		for i := len(revs) - 1; i >= 0; i-- {
			if r := revs[i]; r.deletion == deletion {
				tag := "w:ins"
				if deletion {
					tag = "w:del"
				}
				b.WriteString("<" + tag + w.change(n, r.author, r.date) + "/>")
				break
			}
		}
	}
	return b.String()
}

// formattingChange writes a tracked formatting change: the element named tag
// holding the earlier properties, which old writes from the annotation's
// content.
func (w *writer) formattingChange(n markup.Node, tag, container string, old func(markup.Node) string) string {
	if n.IsZero() {
		return ""
	}
	inner := old(n.Child(nsAML, "content").Child(Namespace, container))
	return "<w:" + tag + w.change(n, amlAttr(n, "author"), amlAttr(n, "createdate")) + ">" + inner + "</w:" + tag + ">"
}

// paragraphProperties writes a whole w:pPr, or nothing. mark is false for
// the properties of styles and list levels, which have no paragraph mark.
func (w *writer) paragraphProperties(n markup.Node, revs []*revision, mark bool) string {
	var b strings.Builder
	marks, formatting := w.annotations(n)
	w.properties(&b, n, paragraphTable)
	if mark {
		rPr := n.Child(Namespace, "rPr")
		b.WriteString(w.runProperties(rPr, append(revs[:len(revs):len(revs)], marks...), true))
		if sect := n.Child(Namespace, "sectPr"); !sect.IsZero() {
			b.WriteString(w.sectionProperties(sect))
		}
	}
	b.WriteString(w.formattingChange(formatting, "pPrChange", "pPr", func(old markup.Node) string {
		var o strings.Builder
		w.properties(&o, old, paragraphTable)
		return "<w:pPr>" + o.String() + "</w:pPr>"
	}))
	if b.Len() == 0 {
		return ""
	}
	return "<w:pPr>" + b.String() + "</w:pPr>"
}

// runProperties writes a whole w:rPr, or nothing. In the properties of a
// paragraph mark, revs says how the mark itself was changed.
func (w *writer) runProperties(n markup.Node, revs []*revision, mark bool) string {
	var b strings.Builder
	marks, formatting := w.annotations(n)
	if mark {
		b.WriteString(w.marks(n, append(revs[:len(revs):len(revs)], marks...)))
	}
	w.properties(&b, n, runTable)
	b.WriteString(w.formattingChange(formatting, "rPrChange", "rPr", func(old markup.Node) string {
		var o strings.Builder
		w.properties(&o, old, runTable)
		return "<w:rPr>" + o.String() + "</w:rPr>"
	}))
	if b.Len() == 0 {
		return ""
	}
	return "<w:rPr>" + b.String() + "</w:rPr>"
}

// inline writes the content of a paragraph, gathering neighbouring runs of one
// tracked change under one element.
type inline struct {
	w    *writer
	b    *strings.Builder
	open []*revision
}

func (in *inline) close() {
	for i := len(in.open) - 1; i >= 0; i-- {
		if in.open[i].deletion {
			in.b.WriteString("</w:del>")
		} else {
			in.b.WriteString("</w:ins>")
		}
	}
	in.open = nil
}

func (in *inline) under(n markup.Node, revs []*revision) {
	if len(revs) == len(in.open) {
		same := true
		for i, r := range revs {
			same = same && in.open[i] == r
		}
		if same {
			return
		}
	}
	in.close()
	for _, r := range revs {
		tag := "w:ins"
		if r.deletion {
			tag = "w:del"
		}
		in.b.WriteString("<" + tag + in.w.change(n, r.author, r.date) + ">")
	}
	in.open = revs
}

func (in *inline) content(n markup.Node, revs []*revision) {
	w := in.w
	for e := range n.Elements() {
		switch e.NamespaceURI() {
		case Namespace:
			switch e.LocalName() {
			case "pPr", "proofErr":
			case "r":
				in.run(e, revs, markup.Node{})
			case "hlink":
				in.link(e, revs)
			case "fldSimple":
				in.close()
				in.b.WriteString("<w:fldSimple")
				instr, _ := e.Attr(Namespace, "instr")
				common.Attr(in.b, "w:instr", instr)
				w.attributes(in.b, e, attrs("fldLock/o dirty/o"))
				in.b.WriteString(">")
				in.content(e, revs)
				in.close()
				in.b.WriteString("</w:fldSimple>")
			default:
				w.c.Unmapped(e)
			}
		case nsAux:
		case nsAML:
			if annotationType(e) == "Word.Comment" {
				in.close()
				in.b.WriteString(w.comment(e, ""))
				continue
			}
			if t := annotationType(e); t != "Word.Insertion" && t != "Word.Deletion" {
				in.close()
			}
			w.annotation(in.b, e, revs, in.content)
		case nsVML, common.NSOffice, nsVWord:
			w.c.Unmapped(e)
		default:
			w.custom(e)
			in.content(e, revs)
		}
	}
}

func (in *inline) link(n markup.Node, revs []*revision) {
	w := in.w
	var at strings.Builder
	dest, _ := n.Attr(Namespace, "dest")
	anchor, _ := n.Attr(Namespace, "bookmark")
	arb, _ := n.Attr(Namespace, "arbLocation")
	if anchor == "" {
		anchor = arb
	}
	if dest != "" {
		if common.SafeLink(dest) {
			common.Attr(&at, "r:id", w.part.relate("hyperlink", uriReference(dest), true))
		} else {
			w.c.Omit(n, "links", "links of a kind that can run code are left out; their text is kept")
		}
	}
	if anchor != "" {
		common.Attr(&at, "w:anchor", anchor)
	}
	if v, ok := n.Attr(Namespace, "screenTip"); ok {
		common.Attr(&at, "w:tooltip", v)
	}
	if v, ok := n.Attr(Namespace, "target"); ok {
		common.Attr(&at, "w:tgtFrame", v)
	}
	in.close()
	if at.Len() > 0 {
		in.b.WriteString("<w:hyperlink" + at.String() + ">")
	}
	in.content(n, revs)
	in.close()
	if at.Len() > 0 {
		in.b.WriteString("</w:hyperlink>")
	}
}

// uriReference escapes what a relationship target cannot hold.
func uriReference(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c <= 0x20 || c == '"' || c == '<' || c == '>' || c == '\\' || c == '^' || c == '`' ||
			c == '{' || c == '|' || c == '}' || c >= 0x7f {
			const hex = "0123456789ABCDEF"
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// run writes a w:r. A comment or a note in it takes its place among the other
// content.
func (in *inline) run(n markup.Node, revs []*revision, outer markup.Node) {
	w := in.w
	props := n.Child(Namespace, "rPr")
	if props.IsZero() {
		props = outer
	}
	marks, _ := w.annotations(props)
	revs = append(revs[:len(revs):len(revs)], marks...)
	rPr := w.runProperties(props, nil, false)
	deleted := false
	for _, r := range revs {
		deleted = deleted || r.deletion
	}
	var content strings.Builder
	flush := func() {
		if content.Len() > 0 {
			in.under(n, revs)
			in.b.WriteString("<w:r>" + rPr + content.String() + "</w:r>")
			content.Reset()
		}
	}
	for e := range n.Elements() {
		switch e.NamespaceURI() {
		case Namespace:
			if e.LocalName() == "r" {
				// Some writers nest a link's run in the run that styles it.
				w.c.Repaired(e, "nested-run", "a run inside a run is taken as a run of its own")
				flush()
				in.run(e, revs, props)
				continue
			}
			w.runContent(&content, e, deleted)
		case nsAML:
			if annotationType(e) == "Word.Comment" {
				flush()
				in.under(n, revs)
				in.b.WriteString(w.comment(e, rPr))
			} else {
				w.c.Unmapped(e)
			}
		case nsAux:
		default:
			w.c.Unmapped(e)
		}
	}
	flush()
}

func textElement(b *strings.Builder, tag, text string) {
	b.WriteString("<w:" + tag + ` xml:space="preserve">` + common.Escape(text) + "</w:" + tag + ">")
}

func (w *writer) runContent(b *strings.Builder, e markup.Node, deleted bool) {
	switch name := e.LocalName(); name {
	case "rPr":
	case "t", "delText":
		tag := "t"
		if deleted {
			tag = "delText"
		}
		textElement(b, tag, e.Text())
	case "instrText", "delInstrText":
		tag := "instrText"
		if deleted {
			tag = "delInstrText"
		}
		textElement(b, tag, e.Text())
	case "tab", "cr", "noBreakHyphen", "softHyphen", "pgNum", "footnoteRef", "endnoteRef", "separator",
		"continuationSeparator", "annotationRef", "lastRenderedPageBreak":
		b.WriteString("<w:" + name + "/>")
	case "br":
		b.WriteString("<w:br")
		w.attributes(b, e, []attrSpec{
			{from: "type", to: "type", kind: kEnum, enum: enum("page column text-wrapping")},
			{from: "clear", to: "clear", kind: kEnum, enum: enum("none left right all")}})
		b.WriteString("/>")
	case "sym":
		var at strings.Builder
		w.attributes(&at, e, attrs("font/s char/h"))
		b.WriteString("<w:sym" + at.String() + "/>")
	case "fldChar":
		var at strings.Builder
		written := w.attributes(&at, e, []attrSpec{
			{from: "fldCharType", to: "fldCharType", kind: kEnum, enum: enum("begin separate end")},
			{from: "fldLock", to: "fldLock", kind: kOnOff}, {from: "dirty", to: "dirty", kind: kOnOff}})
		if written["fldCharType"] {
			b.WriteString("<w:fldChar" + at.String() + "/>")
		}
		if !e.Child(Namespace, "fldData").IsZero() {
			w.c.Omit(e, "objects", "the private data of fields is left out")
		}
	case "footnote":
		w.note(b, e, 0)
	case "endnote":
		w.note(b, e, 1)
	case "pict":
		w.pict(b, e)
	default:
		w.c.Unmapped(e)
	}
}

var noteKinds = [2]struct{ name, parts string }{{"footnote", "footnotes"}, {"endnote", "endnotes"}}

// note writes the note a run holds into the notes part and a reference to it
// where it stood.
func (w *writer) note(b *strings.Builder, n markup.Node, kind int) {
	k := noteKinds[kind]
	if w.part.name == "/word/footnotes.xml" || w.part.name == "/word/endnotes.xml" {
		w.c.Repaired(n, "nested-note", "a note inside a note is left out")
		return
	}
	// Ids 0 and 1 are the separators.
	id := strconv.Itoa(w.noteCount[kind] + 2)
	w.noteCount[kind]++
	main := w.part
	w.part = w.shared(part{name: "/word/" + k.parts + ".xml", contentType: mimeW + k.parts + "+xml"})
	s := &story{w: w}
	s.blocks(n, nil)
	if !s.endsInParagraph {
		s.b.WriteString("<w:p/>")
	}
	w.part = main
	w.notes[kind].WriteString("<w:" + k.name + ` w:id="` + id + `">` + s.b.String() + "</w:" + k.name + ">")
	b.WriteString("<w:" + k.name + "Reference")
	if v, _ := n.Attr(Namespace, "suppressRef"); v == "on" {
		b.WriteString(` w:customMarkFollows="1"`)
	}
	b.WriteString(` w:id="` + id + `"/>`)
}

// shared returns the part of a name that many places write into.
func (w *writer) shared(p part) *part {
	if q := w.side[p.name]; q != nil {
		return q
	}
	w.side[p.name] = &p
	return &p
}
