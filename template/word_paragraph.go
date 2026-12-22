package template

import (
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// paragraph writes a rendered paragraph, which an inserted fragment may split
// into several. sect holds section properties to end it with. It reports
// whether anything was written.
func (c *composer) paragraph(w *strings.Builder, o *out, sect string) bool {
	el := o.src.ref.(*wordRef).el
	if sect == "" && !rebuilt(o.src) {
		for _, p := range o.pieces {
			if p.kind == pieceObject {
				c.note(o.src.segments[p.seg].ref.(*wordSeg), p)
			}
		}
		w.Write(el.XML())
		return true
	}
	pw := &paragraphWriter{c: c, el: el, p: prefixOf(el)}
	for _, p := range o.pieces {
		seg := o.src.segments[p.seg].ref.(*wordSeg)
		switch p.kind {
		case pieceText:
			pw.text(seg.chain, p.text)
		case pieceObject:
			pw.object(seg, p)
		case pieceLink:
			pw.link(seg.chain, p)
		case pieceImage:
			pw.image(o.src, seg.chain, p)
		case pieceHTML, pieceMarkdown:
			pw.rich(o.src, seg.chain, p)
		case pieceBreak:
			pw.split("")
		}
	}
	return pw.finish(w, sect)
}

// rebuilt reports whether a paragraph has to be written anew.
func rebuilt(n *node) bool {
	for _, t := range n.tokens {
		switch t.kind {
		case tokText:
		case tokObject:
			s := n.segments[t.seg]
			if s.ref.(*wordSeg).note.id == "" && slices.ContainsFunc(s.subs, dirty) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

// note renders the note an object refers to, for this reference.
func (c *composer) note(seg *wordSeg, p piece) {
	if seg.note.id == "" || len(p.subs) == 0 {
		return
	}
	n := c.b.notes[seg.note]
	part := c.part
	c.part = n.tree.ref.(*wordRef).part
	var w strings.Builder
	c.container(&w, n.tree, p.subs[0])
	c.part = part
	c.queue[seg.note] = append(c.queue[seg.note], w.String())
}

// paragraphWriter rebuilds the runs of a paragraph and the elements around
// them.
type paragraphWriter struct {
	c  *composer
	el markup.Node
	p  string // prefix of the paragraph's namespace, with its colon

	buf   strings.Builder // the content of the current paragraph
	stack []markup.Node   // the open wrappers
	run   strings.Builder // text not yet written
	// done holds what is complete: paragraph contents, and whole blocks.
	done []fragment
}

type fragment struct {
	xml   string
	block bool // a whole element, not the content of a paragraph
}

func (w *paragraphWriter) flush() {
	if w.run.Len() > 0 {
		writeText(&w.buf, w.p, w.run.String())
		w.run.Reset()
	}
}

// writeText writes the content of a run: tabs, line feeds and form feeds
// become w:tab, w:br and page breaks.
func writeText(b *strings.Builder, p, s string) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for s != "" {
		i := strings.IndexAny(s, "\n\t\f\r")
		if i < 0 {
			i = len(s)
		}
		if t := s[:i]; t != "" {
			b.WriteString("<" + p + "t")
			if t[0] == ' ' || t[len(t)-1] == ' ' || strings.Contains(t, "  ") {
				b.WriteString(` xml:space="preserve"`)
			}
			b.WriteString(">" + markup.Escape(t) + "</" + p + "t>")
		}
		if i == len(s) {
			return
		}
		switch s[i] {
		case '\t':
			b.WriteString("<" + p + "tab/>")
		case '\f':
			b.WriteString("<" + p + "br " + p + `type="page"/>`)
		default:
			b.WriteString("<" + p + "br/>")
		}
		s = s[i+1:]
	}
}

// openTo closes and opens wrappers until exactly chain is open.
func (w *paragraphWriter) openTo(chain []markup.Node) {
	w.flush()
	same := 0
	for same < len(w.stack) && same < len(chain) && w.stack[same] == chain[same] {
		same++
	}
	for i := len(w.stack) - 1; i >= same; i-- {
		if e := w.stack[i]; isW(e, "sdt") {
			closeTag(&w.buf, e.Child(nsW, "sdtContent"))
			closeTag(&w.buf, e)
		} else {
			closeTag(&w.buf, e)
		}
	}
	for _, e := range chain[same:] {
		openTag(&w.buf, e)
		for c := range e.Elements() {
			switch {
			case isW(c, "rPr") && isW(e, "r"), isW(c, "sdtPr"), isW(c, "sdtEndPr"), isW(c, "smartTagPr"), isW(c, "customXmlPr"):
				w.buf.Write(c.XML())
			}
		}
		if isW(e, "sdt") {
			openTag(&w.buf, e.Child(nsW, "sdtContent"))
		}
	}
	w.stack = append(w.stack[:same], chain[same:]...)
}

func (w *paragraphWriter) text(chain []markup.Node, s string) {
	if !slices.Equal(w.stack, chain) {
		w.openTo(chain)
	}
	w.run.WriteString(s)
}

func (w *paragraphWriter) object(seg *wordSeg, p piece) {
	w.c.note(seg, p)
	w.openTo(seg.chain)
	if len(seg.boxes) == 0 {
		w.buf.Write(seg.el.XML())
		return
	}
	subs := p.subs
	if seg.note.id != "" {
		subs = subs[1:]
	}
	// The fallback for older programs shows the same text as the choice.
	replaced := map[markup.Node]string{}
	var rendered []string
	for i, box := range seg.boxes {
		var b strings.Builder
		tree := w.c.b.boxes[box]
		if i < len(subs) && tree != nil {
			w.c.container(&b, tree, subs[i])
			replaced[box] = b.String()
		}
		rendered = append(rendered, b.String())
	}
	k := 0
	for _, box := range textBoxes(seg.el, true) {
		if !slices.Contains(seg.boxes, box) {
			if k < len(rendered) && rendered[k] != "" {
				replaced[box] = rendered[k]
			}
			k++
		}
	}
	writeReplaced(&w.buf, seg.el, replaced)
}

// writeReplaced writes n with some of its descendants replaced.
func writeReplaced(w *strings.Builder, n markup.Node, replaced map[markup.Node]string) {
	if s, ok := replaced[n]; ok {
		w.WriteString(s)
		return
	}
	inside := false
	for r := range replaced {
		for p := r.Parent(); !p.IsZero() && !inside; p = p.Parent() {
			inside = p == n
		}
	}
	if !inside {
		w.Write(n.XML())
		return
	}
	openTag(w, n)
	for c := n.FirstChild(); !c.IsZero(); c = c.Next() {
		writeReplaced(w, c, replaced)
	}
	closeTag(w, n)
}

// runProperties writes the w:rPr of a run of the template, with more
// properties set in it.
func runProperties(p string, run markup.Node, add []property) string {
	var props []property
	if !run.IsZero() {
		if rPr := run.Child(nsW, "rPr"); !rPr.IsZero() {
			for c := range rPr.Elements() {
				name := c.LocalName()
				if c.Name().Space != nsW {
					name = ""
				}
				props = append(props, property{name, string(c.XML())})
			}
		}
	}
	for _, a := range add {
		a.xml = "<" + p + a.name + a.xml + "/>"
		if i := slices.IndexFunc(props, func(x property) bool { return x.name == a.name }); i >= 0 {
			props[i] = a
		} else {
			props = append(props, a)
		}
	}
	if len(props) == 0 {
		return ""
	}
	rank := func(x property) int {
		if i := slices.Index(runPropertyOrder, x.name); i >= 0 {
			return i
		}
		return len(runPropertyOrder) - 1 // before rPrChange
	}
	slices.SortStableFunc(props, func(a, b property) int { return rank(a) - rank(b) })
	var b strings.Builder
	b.WriteString("<" + p + "rPr>")
	for _, x := range props {
		b.WriteString(x.xml)
	}
	b.WriteString("</" + p + "rPr>")
	return b.String()
}

// property is a child of w:rPr: its local name and either its XML or, to be
// added, its attributes.
type property struct{ name, xml string }

// The order of the children of w:rPr (ECMA-376 Part 1, 17.3.2).
var runPropertyOrder = []string{"rStyle", "rFonts", "b", "bCs", "i", "iCs", "caps", "smallCaps", "strike", "dstrike",
	"outline", "shadow", "emboss", "imprint", "noProof", "snapToGrid", "vanish", "webHidden", "color", "spacing", "w",
	"kern", "position", "sz", "szCs", "highlight", "u", "effect", "bdr", "shd", "fitText", "vertAlign", "rtl", "cs", "em",
	"lang", "eastAsianLayout", "specVanish", "oMath", "rPrChange"}

func runOf(chain []markup.Node) markup.Node {
	if len(chain) > 0 && isW(chain[len(chain)-1], "r") {
		return chain[len(chain)-1]
	}
	return markup.Node{}
}

// linked reports whether a link cannot be made inside chain.
func linked(chain []markup.Node) bool {
	return slices.ContainsFunc(chain, func(e markup.Node) bool { return isW(e, "hyperlink") || isW(e, "fldSimple") })
}

// hyperlink writes a link around a run.
func (w *paragraphWriter) hyperlink(b *strings.Builder, url string, run string) {
	p := w.p
	b.WriteString("<" + p + "hyperlink ")
	if anchor, ok := strings.CutPrefix(url, "#"); ok {
		b.WriteString(p + `anchor="` + markup.Escape(anchor) + `">`)
	} else {
		b.WriteString(`xmlns:r="` + w.c.namespace(nsR) + `" r:id="` + markup.Escape(w.c.externalLink(url)) + `">`)
	}
	b.WriteString(run + "</" + p + "hyperlink>")
}

func (w *paragraphWriter) link(chain []markup.Node, p piece) {
	if linked(chain) || len(chain) == 0 {
		w.text(chain, p.text)
		return
	}
	run := runOf(chain)
	w.openTo(chain[:len(chain)-1])
	var b strings.Builder
	style := w.c.style("Hyperlink")
	b.WriteString("<" + w.p + "r>")
	b.WriteString(runProperties(w.p, run, []property{{"rStyle", " " + w.p + `val="` + markup.Escape(style) + `"`}}))
	writeText(&b, w.p, p.text)
	b.WriteString("</" + w.p + "r>")
	w.hyperlink(&w.buf, p.url, b.String())
}

func (w *paragraphWriter) image(n *node, chain []markup.Node, p piece) {
	if p.value.kind == vNull {
		return
	}
	pic, ok := sniffPicture(pictureData(p.value))
	if !ok {
		w.c.drop(n, codeImageUnsupported, "the value is not a PNG, JPEG, GIF or BMP picture")
		return
	}
	id := w.c.picture(pic)
	if id == "" {
		return
	}
	cx, cy := pic.size(p.opts)
	sid := next(&w.c.ids.drawing)
	x, y := strconv.FormatInt(cx, 10), strconv.FormatInt(cy, 10)
	w.openTo(chain)
	w.buf.WriteString("<" + w.p + "drawing>" +
		`<wp:inline xmlns:wp="` + w.c.namespace(nsWP) + `" distT="0" distB="0" distL="0" distR="0"><wp:extent cx="` + x + `" cy="` + y + `"/>` +
		`<wp:docPr id="` + sid + `" name="Picture ` + sid + `" descr="` + markup.Escape(p.opts["alt"]) + `"/>` +
		`<a:graphic xmlns:a="` + w.c.namespace(nsA) + `"><a:graphicData uri="` + w.c.namespace(nsPic) + `"><pic:pic xmlns:pic="` + w.c.namespace(nsPic) + `">` +
		`<pic:nvPicPr><pic:cNvPr id="` + sid + `" name="Picture ` + sid + `"/><pic:cNvPicPr/></pic:nvPicPr>` +
		`<pic:blipFill><a:blip xmlns:r="` + w.c.namespace(nsR) + `" r:embed="` + markup.Escape(id) + `"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
		`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="` + x + `" cy="` + y + `"/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr>` +
		`</pic:pic></a:graphicData></a:graphic></wp:inline></` + w.p + "drawing>")
}

// drop reports something of an insertion that was left out.
func (c *composer) drop(n *node, code, msg string) {
	c.r.log.Add(diag.Defect{Code: code, Severity: diag.Dropped, Message: msg, Location: n.loc})
}

// picture adds the picture's part and returns the id the current part knows
// it by.
func (c *composer) picture(p picture) string {
	pkg := c.d.Package()
	sum := sha256.Sum256(p.data)
	media := c.media[string(sum[:])]
	if media == nil {
		main := pkg.MainPart().Name()
		dir := main[:strings.LastIndexByte(main, '/')+1]
		name := ""
		for i := len(c.media) + 1; name == "" || pkg.Part(name) != nil; i++ {
			name = dir + "media/image" + strconv.Itoa(i) + "." + p.ext
		}
		c.r.grow(len(p.data))
		var err error
		if media, err = pkg.Add(name, p.contentType, p.data); err != nil {
			c.fail(err)
			return ""
		}
		c.media[string(sum[:])] = media
	}
	key := [2]string{c.part.name, media.Name()}
	if id, ok := c.images[key]; ok {
		return id
	}
	rels, err := pkg.Part(c.part.name).Relationships()
	if err != nil {
		c.fail(err)
		return ""
	}
	c.images[key] = rels.Add(c.namespace(relDoc+"image"), media).ID
	return c.images[key]
}

func (c *composer) externalLink(url string) string {
	key := [2]string{c.part.name, url}
	if id, ok := c.links[key]; ok {
		return id
	}
	rels, err := c.d.Package().Part(c.part.name).Relationships()
	if err != nil {
		c.fail(err)
		return ""
	}
	c.links[key] = rels.AddExternal(c.namespace(relDoc+"hyperlink"), url).ID
	return c.links[key]
}

// Strict documents name these differently (ECMA-376 Part 1, Annex B).
var strictNames = strings.NewReplacer(
	"http://schemas.openxmlformats.org/officeDocument/2006/relationships", "http://purl.oclc.org/ooxml/officeDocument/relationships",
	"http://schemas.openxmlformats.org/drawingml/2006/", "http://purl.oclc.org/ooxml/drawingml/")

func (c *composer) namespace(uri string) string {
	if c.d.Package().Strict() {
		return strictNames.Replace(uri)
	}
	return uri
}

// finish writes the paragraphs.
func (w *paragraphWriter) finish(out *strings.Builder, sect string) bool {
	split := len(w.done) > 0
	w.openTo(nil)
	w.done = append(w.done, fragment{xml: w.buf.String()})
	pPr := w.el.Child(nsW, "pPr")
	ends := sect != "" || !pPr.IsZero() && !pPr.Child(nsW, "sectPr").IsZero()
	wrote := false
	for i, f := range w.done {
		last := i == len(w.done)-1
		switch {
		case f.block:
			out.WriteString(f.xml)
		case split && f.xml == "" && !(last && ends):
			continue
		default:
			openTag(out, w.el)
			add := ""
			if last {
				add = sect
			}
			w.properties(out, pPr, last, add)
			out.WriteString(f.xml)
			closeTag(out, w.el)
		}
		wrote = true
	}
	return wrote
}

// properties writes the paragraph's properties, with or without its section
// break, and with the one in add.
func (w *paragraphWriter) properties(out *strings.Builder, pPr markup.Node, keepSection bool, add string) {
	if pPr.IsZero() {
		if add != "" {
			out.WriteString("<" + w.p + "pPr>" + add + "</" + w.p + "pPr>")
		}
		return
	}
	if keepSection && add == "" {
		out.Write(pPr.XML())
		return
	}
	openTag(out, pPr)
	var change []byte
	for c := range pPr.Elements() {
		switch {
		case isW(c, "pPrChange"):
			change = c.XML()
		case isW(c, "sectPr"):
			if keepSection {
				out.Write(c.XML())
				add = ""
			}
		default:
			out.Write(c.XML())
		}
	}
	out.WriteString(add)
	out.Write(change)
	closeTag(out, pPr)
}
