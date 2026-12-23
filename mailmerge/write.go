package mailmerge

import (
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/imagehead"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const relBase = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"

// story merges one story of one pass: the body, a header or footer, or a note.
type story struct {
	m    *merger
	out  *output
	pass *pass
	part *opc.Part // of the output, for the relationships of pictures
	name string    // of the part in the template
	p    string    // the prefix of the main namespace

	emptied []markup.Node // paragraphs a merge field left nothing in
	boxAt   int           // the record the last text box began at
	inCode  int           // how many field codes the field being evaluated stands in
}

// run merges the fields below root.
func (s *story) run(root markup.Node) error {
	s.p = prefix(root)
	if err := splitRuns(root); err != nil {
		return err
	}
	items, err := s.m.scan(root, s.name)
	if err != nil {
		return err
	}
	if err := s.items(items, 0); err != nil || s.pass.skipped {
		return err
	}
	if !s.m.keepBlankLines {
		return s.removeBlank()
	}
	return nil
}

func (s *story) items(items []item, depth int) error {
	for _, it := range items {
		if s.pass.skipped {
			return nil
		}
		switch {
		case it.field != nil:
			o, err := s.evaluate(it.field)
			if err != nil || s.pass.skipped {
				return err
			}
			if o.keep {
				err = s.items(it.field.nested, depth)
			} else {
				err = s.replace(it.field, o)
			}
			if err != nil {
				return err
			}
		case !it.note.IsZero():
			s.pass.notes = append(s.pass.notes, noteRef{it.note, s.pass.cursor})
		case depth < maxFieldDepth:
			items, err := s.m.scan(it.box, s.name)
			if err != nil {
				return err
			}
			// The older form of a text box, kept beside the newer one, shows
			// the same record and moves past none.
			fallback := false
			for n := it.box; !n.IsZero(); n = n.Parent() {
				fallback = fallback || n.Name().Space == nsMC && n.LocalName() == "Fallback"
			}
			after := s.pass.cursor
			if fallback {
				s.pass.cursor = s.boxAt
			} else {
				s.boxAt = s.pass.cursor
			}
			if err := s.items(items, depth+1); err != nil {
				return err
			}
			if fallback {
				s.pass.cursor = after
			}
		}
	}
	return nil
}

// segment is the result of a field up to the end of a paragraph.
type segment struct {
	xml string // runs
	pPr string // of the paragraph the segment ends, for all but the last
}

func (s *story) segments(atoms []atom) []segment {
	var out []segment
	var xml, content, text strings.Builder
	p, rPr, open := s.p, "", false
	flushText := func() {
		if text.Len() > 0 {
			content.WriteString("<" + p + `t xml:space="preserve">` + markup.Escape(text.String()) + "</" + p + "t>")
			text.Reset()
		}
	}
	flushRun := func() {
		flushText()
		if content.Len() > 0 {
			xml.WriteString("<" + p + "r>" + rPr + content.String() + "</" + p + "r>")
			content.Reset()
		}
		open = false
	}
	use := func(properties string) {
		if open && properties != rPr {
			flushRun()
		}
		rPr, open = properties, true
	}
	var write func([]atom, int)
	write = func(atoms []atom, depth int) {
		for _, a := range atoms {
			switch a.kind {
			case groupAtom:
				if depth < maxFieldDepth {
					write(a.group, depth+1)
				}
			case breakAtom:
				flushRun()
				out = append(out, segment{xml.String(), a.pPr})
				xml.Reset()
			case liveAtom:
				flushRun()
				xml.WriteString(a.xml)
			case objectAtom:
				use(a.rPr)
				flushText()
				content.WriteString(a.xml)
			default:
				use(a.rPr)
				switch a.r {
				case '\n':
					flushText()
					content.WriteString("<" + p + "br/>")
				case '\t':
					flushText()
					content.WriteString("<" + p + "tab/>")
				default:
					text.WriteRune(a.r)
				}
			}
		}
	}
	write(atoms, 0)
	flushRun()
	return append(out, segment{xml: xml.String()})
}

// joined puts segments into one paragraph, with line breaks between them.
func (s *story) joined(segments []segment) string {
	parts := make([]string, len(segments))
	for i, g := range segments {
		parts[i] = g.xml
	}
	return strings.Join(parts, "<"+s.p+"r><"+s.p+"br/></"+s.p+"r>")
}

func insertBefore(n markup.Node, xml string) error {
	if xml == "" {
		return nil
	}
	_, err := n.InsertXMLBefore(xml)
	return err
}

// isMarker reports an element that marks a place and holds no content.
func isMarker(n markup.Node) bool {
	switch wName(n) {
	case "bookmarkStart", "bookmarkEnd", "commentRangeStart", "commentRangeEnd", "permStart", "permEnd":
		return true
	}
	return false
}

func isProperties(n markup.Node) bool {
	switch wName(n) {
	case "pPr", "rPr", "sdtPr", "sdtEndPr", "tblPr", "tblGrid", "tblPrEx", "trPr", "tcPr":
		return true
	}
	return false
}

// cut removes what lies between the runs b and e, keeping the elements that
// hold either of them.
func cut(b, e markup.Node) error {
	above := map[markup.Node]bool{}
	for n := e; !n.IsZero(); n = n.Parent() {
		above[n] = true
	}
	var err error
	remove := func(n markup.Node) {
		if !isMarker(n) && !isProperties(n) && err == nil {
			err = n.Remove()
		}
	}
	top := b
	for ; !top.Parent().IsZero() && !above[top.Parent()]; top = top.Parent() {
		for n := top.NextElement(); !n.IsZero(); {
			next := n.NextElement()
			remove(n)
			n = next
		}
	}
	bottom := e
	for ; bottom.Parent() != top.Parent() && !bottom.Parent().IsZero(); bottom = bottom.Parent() {
		for n := bottom.PrevElement(); !n.IsZero(); {
			prev := n.PrevElement()
			remove(n)
			n = prev
		}
	}
	for n := top.NextElement(); !n.IsZero() && n != bottom; {
		next := n.NextElement()
		remove(n)
		n = next
	}
	return err
}

// replace puts the result of a field where the field stood.
func (s *story) replace(f *field, o outcome) error {
	if len(o.blocks) > 0 {
		return s.replaceWithBlocks(f, o.blocks)
	}
	segments := s.segments(o.result)
	for _, g := range segments {
		if err := s.m.spend(len(g.xml) + len(g.pPr)); err != nil {
			return err
		}
	}
	empty := o.merge && len(o.result) == 0
	if !f.simple.IsZero() {
		p := paragraphOf(f.simple)
		if err := insertBefore(f.simple, s.joined(segments)); err != nil {
			return err
		}
		if empty {
			s.emptied = append(s.emptied, p)
		}
		return f.simple.Remove()
	}
	b, e := f.begin.Parent(), f.end.Parent()
	p1, p2 := paragraphOf(b), paragraphOf(e)
	if p1.IsZero() || p2.IsZero() || p1 != p2 && p1.Parent() != p2.Parent() {
		s.m.report("mailmerge.field-unbalanced", diag.Dropped, s.name, f.begin, "a field begins and ends in different containers")
		return nil
	}
	if empty {
		s.emptied = append(s.emptied, p1)
	}
	if err := cut(b, e); err != nil {
		return err
	}
	split := len(segments) > 1 && b.Parent() == p1 && e.Parent() == p2
	if p1 == p2 {
		if !split {
			if err := insertBefore(b, s.joined(segments)); err != nil {
				return err
			}
			if err := b.Remove(); err != nil {
				return err
			}
			return e.Remove()
		}
		// The paragraph is split: what follows the field goes to a new last
		// paragraph, which takes the section break.
		last, err := p1.InsertXMLAfter("<" + s.p + "p>" + pPrOf(p1) + "</" + s.p + "p>")
		if err != nil {
			return err
		}
		for n := e.NextElement(); !n.IsZero(); {
			next := n.NextElement()
			if err := last.AppendChild(n); err != nil {
				return err
			}
			n = next
		}
		if x := p1.Child(nsW, "pPr").Child(nsW, "sectPr"); !x.IsZero() {
			if err := x.Remove(); err != nil {
				return err
			}
		}
		if err := e.Remove(); err != nil {
			return err
		}
		return s.spread(b, last, segments)
	}
	if split {
		if err := e.Remove(); err != nil {
			return err
		}
		return s.spread(b, p2, segments)
	}
	if err := insertBefore(b, s.joined(segments)); err != nil {
		return err
	}
	if err := b.Remove(); err != nil {
		return err
	}
	// The two paragraphs become one.
	var rest []markup.Node
	inside := e
	for inside.Parent() != p2 {
		inside = inside.Parent()
	}
	for n := inside; !n.IsZero(); n = n.NextElement() {
		if n != e {
			rest = append(rest, n)
		}
	}
	for _, n := range rest {
		if err := p1.AppendChild(n); err != nil {
			return err
		}
	}
	if pPr := p2.Child(nsW, "pPr"); !pPr.Child(nsW, "sectPr").IsZero() {
		if old := p1.Child(nsW, "pPr"); !old.IsZero() {
			if err := old.Remove(); err != nil {
				return err
			}
		}
		if _, err := p1.PrependXML(string(pPr.XML())); err != nil {
			return err
		}
	}
	return p2.Remove()
}

// spread puts the first segment before the run b, the last at the start of the
// paragraph last, and the others in paragraphs of their own between the two.
func (s *story) spread(b, last markup.Node, segments []segment) error {
	if err := insertBefore(b, segments[0].xml); err != nil {
		return err
	}
	if err := b.Remove(); err != nil {
		return err
	}
	for i := 1; i < len(segments)-1; i++ {
		p, err := last.InsertXMLBefore("<" + s.p + "p>" + segments[i].pPr + segments[i].xml + "</" + s.p + "p>")
		if err != nil {
			return err
		}
		if x := p.Child(nsW, "pPr").Child(nsW, "sectPr"); !x.IsZero() {
			if err := x.Remove(); err != nil {
				return err
			}
		}
	}
	tail := segments[len(segments)-1].xml
	if tail == "" {
		return nil
	}
	first := last.FirstElement()
	if !first.IsZero() && isW(first, "pPr") {
		first = first.NextElement()
	}
	if first.IsZero() {
		_, err := last.AppendXML(tail)
		return err
	}
	return insertBefore(first, tail)
}

// intoCode puts the result of a field nested in the code of one that stays
// into that code, as text.
func (s *story) intoCode(f *field, text string, quoted bool) error {
	if !quoted && (text == "" || strings.ContainsAny(text, " \t\n\"=<>")) {
		text = `"` + strings.ReplaceAll(strings.ReplaceAll(text, `\`, `\\`), `"`, `\"`) + `"`
	}
	at := f.simple
	var b, e markup.Node
	if at.IsZero() {
		b, e = f.begin.Parent(), f.end.Parent()
		if paragraphOf(b) != paragraphOf(e) {
			return nil
		}
		at = b
	}
	text = plain(chars(text, ""))
	run := "<" + s.p + "r>" + rPrOf(at) + "<" + s.p + `instrText xml:space="preserve">` + markup.Escape(text) +
		"</" + s.p + "instrText></" + s.p + "r>"
	if err := s.m.spend(len(run)); err != nil {
		return err
	}
	if !b.IsZero() {
		if err := cut(b, e); err != nil {
			return err
		}
		if err := e.Remove(); err != nil {
			return err
		}
	}
	_, err := at.ReplaceXML(run)
	return err
}

// visible reports whether a paragraph shows anything.
func visible(p markup.Node) bool {
	for n := range p.Descendants() {
		if n.Kind() != markup.ElementNode {
			continue
		}
		if n.Name().Space == nsMC || n.LocalName() == "oMath" {
			return true
		}
		switch wName(n) {
		case "t":
			if strings.TrimSpace(n.Text()) != "" {
				return true
			}
		case "drawing", "pict", "object", "sym", "fldChar", "fldSimple", "footnoteReference", "endnoteReference",
			"commentReference", "footnoteRef", "endnoteRef", "annotationRef":
			return true
		case "br":
			if t := wAttr(n, "type"); t == "page" || t == "column" {
				return true
			}
		}
	}
	return false
}

// removeBlank drops the paragraphs that held only merge fields which came out
// empty (ECMA-376 Part 1, 17.14.12 says when to keep them).
func (s *story) removeBlank() error {
	for _, p := range s.emptied {
		parent := p.Parent()
		if parent.IsZero() || visible(p) || !p.Child(nsW, "pPr").Child(nsW, "sectPr").IsZero() {
			continue
		}
		// A story keeps a paragraph, and a table cell ends with one.
		others := false
		for n := range parent.Elements() {
			others = others || n != p && (isW(n, "p") || isW(n, "tbl") || isW(n, "sdt"))
		}
		if !others {
			continue
		}
		if isW(parent, "tc") && p.NextElement().IsZero() && !isW(p.PrevElement(), "p") {
			continue
		}
		var markers []markup.Node
		for n := range p.Elements() {
			if isMarker(n) {
				markers = append(markers, n)
			}
		}
		for _, n := range markers {
			if err := p.InsertBefore(n); err != nil {
				return err
			}
		}
		if err := p.Remove(); err != nil {
			return err
		}
	}
	return nil
}

func int64Attr(n markup.Node, local string) int64 {
	v, _ := n.Attr("", local)
	x, _ := strconv.ParseInt(v, 10, 64)
	return x
}

// Sizes in English Metric Units: a pixel is 1/96 inch, and a picture of no
// stated size is at most six inches wide.
const (
	emuPerPixel = 9525
	maxWidth    = 6 * 914400
)

// picture adds an image to the output and returns the drawing that shows it in
// a box of cx by cy, or in its own size where they are zero. Data that is not
// an image gives an atom without one.
func (s *story) picture(data []byte, cx, cy int64) (atom, error) {
	info, ok := imagehead.Read(data)
	if !ok {
		return atom{}, nil
	}
	if err := s.m.spend(len(data) / 1024); err != nil {
		return atom{}, err
	}
	sum := sha256.Sum256(data)
	media := s.out.media[sum]
	if media == nil {
		var name string
		for i := 1; ; i++ {
			name = "/word/media/merge" + strconv.Itoa(i) + "." + info.Ext
			if s.out.pkg.Part(name) == nil {
				break
			}
		}
		p, err := s.out.pkg.Add(name, info.ContentType, data)
		if err != nil {
			return atom{}, err
		}
		media, s.out.media[sum] = p, p
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return atom{}, err
	}
	rid := ""
	all := slices.Collect(rels.ByType(relBase + "image"))
	for _, r := range all {
		if rels.Part(r) == media {
			rid = r.ID
		}
	}
	if rid == "" {
		rid = rels.Add(relBase+"image", media).ID
	}
	w, h := int64(info.Width)*emuPerPixel, int64(info.Height)*emuPerPixel
	switch {
	case cx > 0 && cy > 0:
		// The picture keeps its shape inside the box.
		if float64(cx)*float64(h) > float64(cy)*float64(w) {
			cx = max(int64(float64(cy)*float64(w)/float64(h)), 1)
		} else {
			cy = max(int64(float64(cx)*float64(h)/float64(w)), 1)
		}
	case w > maxWidth:
		cx, cy = maxWidth, max(int64(float64(h)*maxWidth/float64(w)), 1)
	default:
		cx, cy = w, h
	}
	s.out.ids.drawing++
	id := strconv.FormatInt(s.out.ids.drawing, 10)
	size := `cx="` + strconv.FormatInt(cx, 10) + `" cy="` + strconv.FormatInt(cy, 10) + `"`
	xml := "<" + s.p + "drawing>" +
		`<wp:inline xmlns:wp="` + nsWP + `" distT="0" distB="0" distL="0" distR="0"><wp:extent ` + size + `/>` +
		`<wp:docPr id="` + id + `" name="Picture ` + id + `"/>` +
		`<a:graphic xmlns:a="` + nsA + `"><a:graphicData uri="` + nsPic + `"><pic:pic xmlns:pic="` + nsPic + `">` +
		`<pic:nvPicPr><pic:cNvPr id="` + id + `" name="image.` + info.Ext + `"/><pic:cNvPicPr/></pic:nvPicPr>` +
		`<pic:blipFill><a:blip xmlns:r="` + nsR + `" r:embed="` + rid + `"/><a:stretch><a:fillRect/></a:stretch></pic:blipFill>` +
		`<pic:spPr><a:xfrm><a:off x="0" y="0"/><a:ext ` + size + `/></a:xfrm><a:prstGeom prst="rect"><a:avLst/></a:prstGeom></pic:spPr>` +
		`</pic:pic></a:graphicData></a:graphic></wp:inline></` + s.p + "drawing>"
	return atom{kind: objectAtom, xml: xml, image: data}, nil
}
