package template

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/refit"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/presentation"
)

// deckSurface is a slide or a notes page being filled.
type deckSurface interface {
	presentation.Surface
	EmbedPicture(data []byte) (string, error)
	SetShapeTree(xml string) error
}

// deckWriter composes the shape tree of one slide or notes page.
type deckWriter struct {
	r     *run
	on    deckSurface
	boxes map[string]presentation.Rect // of the shapes, by id
	notes bool
	// refit, when set, collects the shapes whose text is written.
	refit *refit.Shapes
	// invalid is set while writing a shape whose picture could not be made.
	invalid bool
	err     error
}

// slide fills one slide of the result and its notes.
func (b *deckBinder) slide(r *run, s *presentation.Slide, o *out) error {
	for _, tree := range o.kids {
		ref := tree.src.ref.(*deckRef)
		if ref.holder.IsZero() {
			continue
		}
		w := &deckWriter{r: r, on: s, boxes: map[string]presentation.Rect{}, notes: ref.kind == deckNotesTree}
		if w.notes {
			notes := s.Notes()
			if notes == nil {
				continue
			}
			w.on = notes
		} else {
			for shape := range s.Shapes() {
				if t, ok := shape.Transform(); ok && t.Offset.Set && t.Extent.Set {
					at, size := t.Offset.Value, t.Extent.Value
					w.boxes[strconv.FormatUint(uint64(shape.ID()), 10)] = presentation.Rect{X: at.X, Y: at.Y, Width: size.CX, Height: size.CY}
				}
			}
		}
		if !w.notes {
			w.refit = refit.From(r.ctx)
		}
		xml := w.node(tree)
		if w.err != nil || r.stopped() {
			return w.err
		}
		if err := w.on.SetShapeTree(xml); err != nil {
			return err
		}
		if err := distinctIDs(w.on.Node()); err != nil {
			return err
		}
		if w.refit != nil {
			collectRefit(w.refit, s.Part().Name(), w.on.Node())
		}
	}
	return nil
}

// node writes a node of the rendering.
func (w *deckWriter) node(o *out) string {
	ref := o.src.ref.(*deckRef)
	if ref.kind == deckParagraph {
		return w.paragraph(o)
	}
	if ref.holder.IsZero() {
		return string(ref.el.XML())
	}
	var kids []string
	switch ref.kind {
	case deckShape:
		if len(o.src.kids) > 0 {
			return w.shape(o)
		}
	default:
		for _, k := range o.kids {
			if xml := w.node(k); xml != "" {
				kids = append(kids, xml)
			}
		}
	}
	// A table whose rows all went goes with them.
	if ref.kind == deckTable && len(kids) == 0 && len(o.src.kids) > 0 {
		return ""
	}
	return w.wrap(o.src, strings.Join(kids, ""))
}

// wrap writes the element of a node with the children its kids stand for
// replaced by inner.
func (w *deckWriter) wrap(n *node, inner string) string {
	ref := n.ref.(*deckRef)
	replaced := map[markup.Node]bool{}
	for _, k := range n.kids {
		replaced[k.ref.(*deckRef).el] = true
	}
	var before, after strings.Builder
	seen := false
	for c := range ref.holder.Elements() {
		switch {
		case replaced[c]:
			seen = true
		case seen || c.LocalName() == "extLst":
			after.Write(c.XML())
		default:
			before.Write(c.XML())
		}
	}
	// A text body holds a paragraph.
	if inner == "" && ref.holder.LocalName() == "txBody" {
		inner = "<a:p/>"
		for _, k := range n.kids {
			inner = "<" + prefixOf(k.ref.(*deckRef).el) + "p/>"
		}
	}
	var b strings.Builder
	openTag(&b, ref.holder)
	b.WriteString(before.String())
	b.WriteString(inner)
	b.WriteString(after.String())
	closeTag(&b, ref.holder)
	if ref.holder == ref.el {
		return b.String()
	}
	var whole strings.Builder
	writeReplaced(&whole, ref.el, map[markup.Node]string{ref.holder: b.String()})
	return whole.String()
}

// shape writes a shape with text: it may be dropped, or become a picture.
func (w *deckWriter) shape(o *out) string {
	ref := o.src.ref.(*deckRef)
	onSlide := ref.top && !w.notes && ref.el.LocalName() == "sp"
	var images []piece
	var units []*out
	other := false
	for _, k := range o.kids {
		for _, p := range k.pieces {
			switch p.kind {
			case pieceImage:
				images, units = append(images, p), append(units, k)
			case pieceText:
				other = other || strings.TrimSpace(p.text) != ""
			case pieceBreak:
			case pieceObject:
				other = other || !k.src.segments[p.seg].isLink()
			default:
				other = true
			}
		}
	}
	// An image that is not the only content of a slide's shape is reported
	// with its paragraph.
	w.invalid = onSlide && len(images) == 1 && !other
	defer func() { w.invalid = false }()
	if w.invalid {
		if xml, ok := w.picture(o, units[0], images[0]); ok {
			return xml
		}
	}
	// A shape that held only what a block left out goes with it.
	tagged := slices.ContainsFunc(o.src.kids, func(k *node) bool { return k.blockTag })
	if ref.top && tagged && len(images) == 0 && !other && !slices.ContainsFunc(o.kids, func(k *out) bool {
		return slices.ContainsFunc(k.pieces, func(p piece) bool { return p.kind == pieceText && p.text != "" || p.kind == pieceLink })
	}) {
		return ""
	}
	var kids strings.Builder
	for _, k := range o.kids {
		kids.WriteString(w.node(k))
	}
	xml := w.wrap(o.src, kids.String())
	if w.refit != nil && ref.el.LocalName() != "graphicFrame" {
		// The mark stands until the shapes have their final ids.
		body := "<" + ref.holder.QName()
		xml = strings.Replace(xml, body, body+" "+refitMark+`="1"`, 1)
	}
	return xml
}

// refitMark names an attribute that a text body carries only between being
// written and being read back.
const refitMark = "onedocumentRefit"

// collectRefit takes the marks off the text bodies below n and adds the shapes
// that held them to set.
func collectRefit(set *refit.Shapes, part string, n markup.Node) {
	for body := range n.Descendants() {
		if body.LocalName() != "txBody" || !body.RemoveAttr("", refitMark) {
			continue
		}
		properties := childElement(childElement(body.Parent(), "nvSpPr"), "cNvPr")
		if v, ok := properties.Attr("", "id"); ok {
			if id, err := strconv.ParseUint(v, 10, 32); err == nil {
				set.Add(part, uint32(id))
			}
		}
	}
}

func (s segment) isLink() bool {
	_, ok := s.ref.(*deckLink)
	return ok
}

// picture writes a p:pic in the place of a shape. It reports false when the
// shape is to be written as it is, without the picture.
func (w *deckWriter) picture(o, unit *out, p piece) (string, bool) {
	if p.value.kind == vNull {
		return "", false
	}
	shape := o.src.ref.(*deckRef).el
	invalid := func(msg string) (string, bool) {
		w.r.report(unit.src, 0, codeDeckImage, diag.Dropped, msg)
		return "", false
	}
	image, ok := sniffPicture(pictureData(p.value))
	if !ok {
		return invalid("the value is not a PNG, JPEG, GIF or BMP picture")
	}
	nv := childElement(shape, "nvSpPr")
	id, _ := childElement(nv, "cNvPr").Attr("", "id")
	box, ok := w.boxes[id]
	if !ok || box.Width <= 0 || box.Height <= 0 {
		cx, cy := image.size(nil)
		box.Width, box.Height = drawing.EMU(cx), drawing.EMU(cy)
	}
	fit := p.opts["fit"]
	crop := ""
	// How much wider the picture is than the box, for their heights.
	wide := float64(image.width) / float64(image.height) * float64(box.Height) / float64(box.Width)
	switch fit {
	case "stretch":
	case "cover":
		cut := func(ratio float64) string { return strconv.Itoa(int(math.Round((1 - ratio) / 2 * 100000))) }
		if wide > 1 {
			crop = `<a:srcRect l="` + cut(1/wide) + `" r="` + cut(1/wide) + `"/>`
		} else if wide < 1 {
			crop = `<a:srcRect t="` + cut(wide) + `" b="` + cut(wide) + `"/>`
		}
	default:
		if wide > 1 {
			h := drawing.EMU(math.Round(float64(box.Height) / wide))
			box.Y += (box.Height - h) / 2
			box.Height = h
		} else {
			width := drawing.EMU(math.Round(float64(box.Width) * wide))
			box.X += (box.Width - width) / 2
			box.Width = width
		}
	}
	w.r.grow(len(image.data) / 1024)
	rid, err := w.on.EmbedPicture(image.data)
	if err != nil {
		w.err = err
		return "", false
	}
	spPr := childElement(shape, "spPr")
	attrs := ""
	for _, name := range []string{"rot", "flipH", "flipV"} {
		if v, ok := childElement(spPr, "xfrm").Attr("", name); ok {
			attrs += " " + name + `="` + markup.Escape(v) + `"`
		}
	}
	geometry := `<a:prstGeom prst="rect"><a:avLst/></a:prstGeom>`
	for c := range spPr.Elements() {
		if n := c.LocalName(); n == "prstGeom" || n == "custGeom" {
			geometry = string(c.XML())
		}
	}
	var cNvPr strings.Builder
	old := childElement(nv, "cNvPr")
	cNvPr.WriteString("<" + old.QName())
	for a := range old.Attrs() {
		if a.Prefix == "" && a.Name.Local == "descr" && p.opts["alt"] != "" {
			continue
		}
		name := a.Name.Local
		if a.Prefix != "" {
			name = a.Prefix + ":" + name
		}
		cNvPr.WriteString(" " + name + `="` + markup.Escape(a.Value) + `"`)
	}
	if alt := p.opts["alt"]; alt != "" {
		cNvPr.WriteString(` descr="` + markup.Escape(alt) + `"`)
	}
	cNvPr.WriteString(">")
	for c := range old.Elements() {
		cNvPr.Write(c.XML())
	}
	cNvPr.WriteString("</" + old.QName() + ">")
	nvPr := childElement(nv, "nvPr")
	keep := "<p:nvPr/>"
	if !nvPr.IsZero() {
		keep = string(nvPr.XML())
	}
	// The namespaces are those of the slide, Strict or Transitional.
	rel := "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	main := "http://schemas.openxmlformats.org/drawingml/2006/main"
	if uri := shape.NamespaceURI(); strings.HasPrefix(uri, "http://purl.oclc.org/") {
		rel = "http://purl.oclc.org/ooxml/officeDocument/relationships"
		main = "http://purl.oclc.org/ooxml/drawingml/main"
	}
	num := func(v int64) string { return strconv.FormatInt(v, 10) }
	return `<p:pic xmlns:p="` + markup.Escape(shape.NamespaceURI()) + `" xmlns:a="` + markup.Escape(main) + `" xmlns:r="` + rel + `">` +
		`<p:nvPicPr>` + cNvPr.String() + `<p:cNvPicPr><a:picLocks noChangeAspect="1"/></p:cNvPicPr>` + keep + `</p:nvPicPr>` +
		`<p:blipFill><a:blip r:embed="` + markup.Escape(rid) + `"/>` + crop + `<a:stretch><a:fillRect/></a:stretch></p:blipFill>` +
		`<p:spPr><a:xfrm` + attrs + `><a:off x="` + num(int64(box.X)) + `" y="` + num(int64(box.Y)) + `"/><a:ext cx="` +
		num(int64(box.Width)) + `" cy="` + num(int64(box.Height)) + `"/></a:xfrm>` + geometry + `</p:spPr></p:pic>`, true
}

// The order of the children of a:rPr that may follow a:hlinkClick (ECMA-376
// Part 1, 21.1.2.3.9).
var afterClick = []string{"hlinkMouseOver", "rtl", "extLst"}

// runMarkup writes the a:rPr of a run with its hyperlink replaced by link,
// which is "" to have none.
func runMarkup(p string, rPr markup.Node, link string) string {
	if rPr.IsZero() {
		if link == "" {
			return ""
		}
		return "<" + p + "rPr>" + link + "</" + p + "rPr>"
	}
	var b strings.Builder
	openTag(&b, rPr)
	for c := range rPr.Elements() {
		if c.LocalName() == "hlinkClick" {
			continue
		}
		if slices.Contains(afterClick, c.LocalName()) {
			b.WriteString(link)
			link = ""
		}
		b.Write(c.XML())
	}
	b.WriteString(link)
	closeTag(&b, rPr)
	return b.String()
}

// click writes an a:hlinkClick to a URL outside the presentation.
func (w *deckWriter) click(p, typ, url string) string {
	rels, err := w.on.Part().Relationships()
	if err != nil {
		w.err = err
		return ""
	}
	url = strings.ReplaceAll(url, " ", "%20")
	id := ""
	for rel := range rels.ByType(typ) {
		if rel.External && rel.Target == url {
			id = rel.ID
		}
	}
	if id == "" {
		id = rels.AddExternal(typ, url).ID
	}
	space := "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	if strings.HasPrefix(typ, "http://purl.oclc.org/") {
		space = "http://purl.oclc.org/ooxml/officeDocument/relationships"
	}
	return "<" + p + `hlinkClick xmlns:r="` + space + `" r:id="` + markup.Escape(id) + `"/>`
}

// paragraph writes a rendered paragraph, which an inserted fragment may split
// into several.
func (w *deckWriter) paragraph(o *out) string {
	el := o.src.ref.(*deckRef).el
	rebuilt := slices.ContainsFunc(o.src.tokens, func(t token) bool {
		return t.kind != tokText && (t.kind != tokObject || o.src.segments[t.seg].isLink())
	})
	if !rebuilt {
		return string(el.XML())
	}
	p := prefixOf(el)
	// The targets of links, as this copy of the paragraph has them.
	targets := map[markup.Node]*deckLink{}
	urls := map[markup.Node]string{}
	for _, pc := range o.pieces {
		if pc.kind != pieceObject {
			continue
		}
		if l, ok := o.src.segments[pc.seg].ref.(*deckLink); ok && len(pc.subs) > 0 {
			var url strings.Builder
			for _, u := range pc.subs[0] {
				url.WriteString(pieceString(w.r, o.src, u.pieces))
			}
			targets[l.run], urls[l.run] = l, url.String()
		}
	}
	properties := func(run markup.Node) string {
		rPr := childElement(run, "rPr")
		if l := targets[run]; l != nil {
			link := ""
			if linkAllowed(urls[run]) && !strings.HasPrefix(urls[run], "#") {
				link = w.click(p, l.typ, urls[run])
			}
			return runMarkup(p, rPr, link)
		}
		if rPr.IsZero() {
			return ""
		}
		return string(rPr.XML())
	}
	var done, content strings.Builder
	var pPr, end string
	if n := childElement(el, "pPr"); !n.IsZero() {
		pPr = string(n.XML())
	}
	if n := childElement(el, "endParaRPr"); !n.IsZero() {
		end = string(n.XML())
	}
	finish := func() {
		openTag(&done, el)
		done.WriteString(pPr + content.String() + end)
		closeTag(&done, el)
		content.Reset()
	}
	// Text of one segment is one run.
	var text strings.Builder
	current := -1
	write := func(run markup.Node, rPr, s string) {
		for i, line := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\v", "\n"), "\n") {
			if i > 0 {
				content.WriteString("<" + p + "br>" + rPr + "</" + p + "br>")
			}
			if line != "" {
				content.WriteString("<" + p + "r>" + rPr + "<" + p + "t>" + markup.Escape(line) + "</" + p + "t></" + p + "r>")
			}
		}
	}
	flush := func() {
		if current < 0 {
			return
		}
		source := o.src.segments[current].ref.(markup.Node)
		s := text.String()
		text.Reset()
		current = -1
		switch source.LocalName() {
		case "fld":
			if s == childElement(source, "t").Text() {
				content.Write(source.XML())
				return
			}
		case "br":
			if s == "\v" {
				content.Write(source.XML())
				return
			}
		}
		write(source, properties(source), s)
	}
	for _, pc := range o.pieces {
		if pc.kind == pieceText {
			if current != pc.seg {
				flush()
				current = pc.seg
			}
			text.WriteString(pc.text)
			continue
		}
		if pc.kind == pieceObject && o.src.segments[pc.seg].isLink() {
			continue
		}
		flush()
		switch source, _ := o.src.segments[pc.seg].ref.(markup.Node); pc.kind {
		case pieceObject:
			content.Write(source.XML())
		case pieceLink:
			rPr := childElement(source, "rPr")
			props := runMarkup(p, rPr, "")
			if !strings.HasPrefix(pc.url, "#") {
				typ := "http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink"
				if uri, _ := el.LookupNamespace(el.Prefix()); strings.HasPrefix(uri, "http://purl.oclc.org/") {
					typ = "http://purl.oclc.org/ooxml/officeDocument/relationships/hyperlink"
				}
				props = runMarkup(p, rPr, w.click(p, typ, pc.url))
			}
			write(source, props, pc.text)
		case pieceHTML, pieceMarkdown:
			if s := pc.value.printed(0); s != "" {
				w.r.count(s)
				w.r.report(o.src, 0, codeDeckInjection, diag.Dropped, "the value is inserted as plain text")
				write(source, properties(source), s)
			}
		case pieceImage:
			if pc.value.kind != vNull && !w.invalid {
				w.r.report(o.src, 0, codeDeckPosition, diag.Dropped, "a picture takes the place of a shape of a slide that holds nothing else")
			}
		case pieceBreak:
			finish()
		}
	}
	flush()
	finish()
	return done.String()
}

// distinctIDs gives the shapes and table rows that were copied ids of their
// own; the first keeps its id.
func distinctIDs(root markup.Node) error {
	var shapes, rows []markup.Node
	var last, lastRow uint64
	for n := range root.Descendants() {
		switch n.LocalName() {
		case "cNvPr":
			shapes = append(shapes, n)
			v, _ := n.Attr("", "id")
			id, _ := strconv.ParseUint(v, 10, 32)
			last = max(last, id)
		case "rowId":
			rows = append(rows, n)
			v, _ := n.Attr("", "val")
			id, _ := strconv.ParseUint(v, 10, 32)
			lastRow = max(lastRow, id)
		}
	}
	renumber := func(list []markup.Node, name string, last uint64) error {
		seen := map[string]bool{}
		for _, n := range list {
			v, ok := n.Attr("", name)
			if !ok {
				continue
			}
			if seen[v] {
				last++
				if err := n.SetAttr("", name, strconv.FormatUint(last&math.MaxUint32, 10)); err != nil {
					return err
				}
			}
			seen[v] = true
		}
		return nil
	}
	if err := renumber(shapes, "id", last); err != nil {
		return err
	}
	return renumber(rows, "val", lastRow)
}
