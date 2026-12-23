package inspect

import (
	"path"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// item is a finding with what removes it, so that what is found and what is
// removed cannot differ.
type item struct {
	Finding
	keep  KeptKind // set when it cannot be removed
	texts []string // removed content, to look for elsewhere
	fns   []func() []string
}

func (it *item) removeAll() (texts []string) {
	for _, f := range it.fns {
		texts = append(texts, f()...)
	}
	return texts
}

type scanner struct {
	d     *scrub.Doc
	items []*item
	index map[string]*item
	used  *uses
	// done names the work that one removal does for every finding: a file may
	// hold any number of relationships that would each ask for it again.
	done    map[string]bool
	entries map[*opc.Part]int // comments counted, by part
}

// once reports whether key is asked for the first time.
func (s *scanner) once(key string) bool {
	if s.done[key] {
		return false
	}
	s.done[key] = true
	return true
}

// textsOnce returns the text of a part the first time it is asked for.
func (s *scanner) textsOnce(q *opc.Part) []string {
	if q == nil || !s.once("texts "+q.Name()) {
		return nil
	}
	return textsOf(s.d.Root(q))
}

// add records n more of something in a part. remove may be nil when something
// else removes it.
func (s *scanner) add(cat Category, q *opc.Part, detail string, n int, keep KeptKind, remove func() []string) *item {
	name := ""
	if q != nil {
		name = q.Name()
	}
	key := string(cat) + "\x00" + name + "\x00" + detail + "\x00" + string(keep)
	it := s.index[key]
	if it == nil {
		it = &item{Finding: Finding{Category: cat, Part: name, Detail: detail}, keep: keep}
		s.index[key] = it
		s.items = append(s.items, it)
	}
	it.Count += n
	if remove != nil {
		it.fns = append(it.fns, remove)
	}
	return it
}

// cut records an element that is removed by removing it, with its text.
func (s *scanner) cut(cat Category, q *opc.Part, detail string, n markup.Node) {
	s.add(cat, q, detail, 1, "", func() []string {
		texts := textsOf(n)
		scrub.Cut(n)
		return texts
	})
}

// textsOf returns the text of an element, one string for each paragraph or
// string item below it.
func textsOf(n markup.Node) []string {
	var out []string
	var loose strings.Builder
	for _, e := range scrub.Elements(n) {
		switch e.LocalName() {
		case "p", "si", "is", "text":
			var b strings.Builder
			for _, t := range scrub.Elements(e) {
				if l := t.LocalName(); l == "t" || l == "delText" {
					b.WriteString(t.Text())
				}
			}
			if b.Len() == 0 {
				b.WriteString(e.Text())
			}
			out = append(out, b.String())
		case "t", "v":
			loose.WriteString(e.Text())
		}
	}
	if len(out) == 0 {
		out = append(out, loose.String())
	}
	return out
}

// findings lists what the items hold, in the order of the categories.
func findings(items []*item) []Finding {
	var out []Finding
	for _, cat := range categories {
		for _, it := range items {
			if it.Category == cat && it.Count > 0 {
				out = append(out, it.Finding)
			}
		}
	}
	return out
}

// scan finds everything in a package. The items are in an order in which they
// can be removed: whole slides and sheets first.
func scan(d *scrub.Doc) ([]*item, error) {
	s := &scanner{d: d, index: map[string]*item{}, done: map[string]bool{}, entries: map[*opc.Part]int{}}
	for _, q := range d.Parts() {
		if err := d.Err(q); err != nil && !strings.EqualFold(path.Ext(q.Name()), ".vml") {
			return nil, err
		}
		if err := d.Stop.Err(); err != nil {
			return nil, err
		}
	}
	switch d.Kind {
	case scrub.Word:
		s.word()
	case scrub.Sheet:
		s.sheet()
	case scrub.Show:
		s.show()
	}
	s.relationships()
	s.properties()
	s.shared()
	rank := func(c Category) int {
		switch c {
		case HiddenSlides:
			return 0
		case HiddenSheets:
			return 1
		case HiddenNames:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(s.items, func(a, b *item) int { return rank(a.Category) - rank(b.Category) })
	return s.items, nil
}

// relationships finds the content that is a part of its own, or a link: it is
// known by the type of the relationship that leads to it.
func (s *scanner) relationships() {
	owners := append([]*opc.Part{nil}, s.d.Parts()...)
	for _, q := range owners {
		rels := s.d.Rels(q)
		if rels == nil {
			continue
		}
		for rel := range rels.All() {
			var target *opc.Part
			if !rel.External {
				target = rels.Part(rel)
				if target == nil {
					continue
				}
			}
			s.relationship(q, rel, target)
		}
	}
}

func (s *scanner) relationship(q *opc.Part, rel opc.Relationship, target *opc.Part) {
	kind := scrub.RelType(rel.Type)
	where := target
	if where == nil {
		where = q
	}
	var cat Category
	n, keep := 1, KeptKind("")
	var before func() []string
	switch kind {
	case "comments", "threadedComment", "commentAuthors", "authors", "commentsExtended", "commentsIds", "commentsExtensible":
		cat = Comments
		var counted bool
		if n, counted = s.entries[target]; !counted {
			for _, e := range scrub.Elements(s.d.Root(target)) {
				switch e.LocalName() {
				case "comment", "cm", "threadedComment":
					n++
				}
			}
			s.entries[target] = n
		} else {
			n = 0
		}
		if kind == "comments" || kind == "threadedComment" {
			n = max(n, 1)
		}
		before = func() []string {
			if s.d.Kind == scrub.Word && kind == "comments" && s.once("anchors") {
				s.commentAnchors()
			}
			if s.d.Kind == scrub.Sheet && kind == "comments" && q != nil && s.once("notes "+q.Name()) {
				s.noteShapes(q)
			}
			return s.textsOnce(target)
		}
		if kind == "commentAuthors" || kind == "authors" || kind == "commentsIds" || kind == "commentsExtensible" {
			n = 0
		}
	case "people", "person":
		cat = PersonalInformation
	case "printerSettings":
		cat = PersonalInformation
	case "thumbnail":
		cat = Thumbnails
	case "customXml":
		cat = CustomXML
		if isInk(target) {
			cat = Ink
		}
	case "ink":
		cat = Ink
	case "tags":
		cat = CustomXML
	case "webextensiontaskpanes", "webextension":
		cat = WebExtensions
	case "control", "activeXControlBinary":
		cat = ActiveX
		if kind == "control" && target != nil && !strings.Contains(strings.ToLower(target.Name()), "activex") {
			return
		}
	case "oleObject", "package", "aFChunk":
		cat = EmbeddedObjects
		if rel.External {
			cat = LinkedContent
		}
	case "image", "video", "audio", "media", "frame", "subDocument", "movie":
		if !rel.External {
			return
		}
		cat = LinkedContent
	case "vbaProject", "wordVbaData", "vbaData":
		cat = Macros
		before = func() []string {
			if s.once("macros") {
				s.macroFree()
			}
			return nil
		}
	case "xlMacrosheet", "xlIntlMacrosheet", "dialogsheet":
		cat, keep = Macros, Unsupported
	case "externalLink":
		cat = ExternalLinks
		before = func() []string {
			if s.once("external") {
				s.externalFormulas()
			}
			return nil
		}
	case "connections", "queryTable":
		cat = DataConnections
		before = func() []string {
			if s.once("tables") {
				s.unbindTables()
			}
			return nil
		}
	case "pivotCacheDefinition":
		cat = PivotCaches
		if q == nil || q != s.d.Pkg.MainPart() {
			return
		}
	case "powerPivotData":
		cat = DataModel
	case "revisionHeaders", "revisionLog", "usernames", "userNames", "changesInfo", "revisionInfo":
		cat = Revisions
	case "notesSlide":
		if s.d.Kind != scrub.Show {
			return
		}
		cat = SpeakerNotes
		before = func() []string { return s.textsOnce(target) }
	default:
		if target == nil || !strings.HasSuffix(strings.ToLower(target.ContentType()), ".model+data") {
			return
		}
		cat = DataModel
	}
	if cat.ReportOnly() {
		s.add(cat, where, kind, n, "", nil)
		return
	}
	if keep != "" {
		s.add(cat, where, kind, n, keep, nil)
		return
	}
	id := rel.ID
	s.add(cat, where, kind, n, "", func() (texts []string) {
		if rels := s.d.Rels(q); rels == nil {
			return nil
		} else if _, ok := rels.ByID(id); !ok {
			return nil
		}
		if before != nil {
			texts = before()
		}
		s.d.DropRel(q, id)
		return texts
	})
}

func isInk(q *opc.Part) bool {
	return q != nil && (strings.Contains(strings.ToLower(q.ContentType()), "inkml") || strings.Contains(strings.ToLower(q.Name()), "/ink/"))
}

// macroFree gives the main part the content type of its kind without macros
// (ECMA-376 Part 2 and [MS-OFFMACRO2] 2.2.1).
func (s *scanner) macroFree() {
	m := s.d.Pkg.MainPart()
	if to, ok := macroFreeTypes[strings.ToLower(m.ContentType())]; ok {
		_ = m.SetContentType("application/vnd.openxmlformats-officedocument." + to + ".main+xml")
	}
}

var macroFreeTypes = map[string]string{
	"application/vnd.ms-word.document.macroenabled.main+xml":           "wordprocessingml.document",
	"application/vnd.ms-word.template.macroenabledtemplate.main+xml":   "wordprocessingml.template",
	"application/vnd.ms-excel.sheet.macroenabled.main+xml":             "spreadsheetml.sheet",
	"application/vnd.ms-excel.template.macroenabled.main+xml":          "spreadsheetml.template",
	"application/vnd.ms-excel.addin.macroenabled.main+xml":             "spreadsheetml.sheet",
	"application/vnd.ms-powerpoint.presentation.macroenabled.main+xml": "presentationml.presentation",
	"application/vnd.ms-powerpoint.slideshow.macroenabled.main+xml":    "presentationml.slideshow",
	"application/vnd.ms-powerpoint.template.macroenabled.main+xml":     "presentationml.template",
}

// properties finds the document properties (ECMA-376 Part 2, 8, and Part 1,
// 22.2 and 22.3).
func (s *scanner) properties() {
	for _, q := range s.d.Related(nil, "core-properties") {
		for n := range s.d.Root(q).Elements() {
			if strings.TrimSpace(n.Text()) != "" {
				s.property(q, n)
			}
		}
	}
	for _, q := range s.d.Related(nil, "extended-properties") {
		for n := range s.d.Root(q).Elements() {
			switch n.LocalName() {
			case "Company", "Manager", "Template", "HyperlinkBase", "TitlesOfParts", "HLinks":
				if strings.TrimSpace(n.Text()) != "" {
					s.property(q, n)
				}
				if n.LocalName() == "TitlesOfParts" {
					if h := n.Parent().Child(n.NamespaceURI(), "HeadingPairs"); !h.IsZero() {
						s.add(Properties, q, n.LocalName(), 0, "", func() []string { scrub.Cut(h); return nil })
					}
				}
			}
		}
	}
	for _, rel := range slices.Collect(s.d.Pkg.Relationships().All()) {
		if scrub.RelType(rel.Type) != "custom-properties" {
			continue
		}
		q := s.d.Pkg.Relationships().Part(rel)
		if n := len(slices.Collect(s.d.Root(q).Elements())); n > 0 {
			s.add(Properties, q, "custom properties", n, "", func() (texts []string) {
				for p := range s.d.Root(q).Elements() {
					for v := range p.Elements() {
						texts = append(texts, v.Text())
					}
				}
				s.d.DropRel(nil, rel.ID)
				return texts
			})
		}
	}
}

// property records a document property. Its value is returned on removal, to
// be looked for elsewhere, unless it is a date, a counter or a list of what
// the document itself shows.
func (s *scanner) property(q *opc.Part, n markup.Node) {
	s.add(Properties, q, n.LocalName(), 1, "", func() []string {
		var texts []string
		switch n.LocalName() {
		case "created", "modified", "lastPrinted", "revision", "version", "language", "TitlesOfParts", "HLinks":
		default:
			if v := n.Text(); !strings.HasPrefix(v, "Normal") {
				texts = []string{v}
			}
		}
		scrub.Cut(n)
		return texts
	})
}

// Namespaces of the extensions that are looked for.
const (
	nsW15  = "http://schemas.microsoft.com/office/word/2012/wordml"
	nsMath = "http://schemas.openxmlformats.org/officeDocument/2006/math"
)

// shared finds what drawings of all three kinds hold: hidden shapes and ink.
func (s *scanner) shared() {
	for _, q := range s.d.Parts() {
		if strings.EqualFold(path.Ext(q.Name()), ".vml") {
			continue // the boxes of cell notes are hidden until pointed at
		}
		for _, e := range scrub.Elements(s.d.Root(q)) {
			switch {
			case e.LocalName() == "contentPart":
				s.cut(Ink, q, "ink", e)
			case e.LocalName() == "cNvPr" || e.LocalName() == "docPr":
				if v := scrub.Val(e, "hidden"); v == "1" || v == "true" {
					s.invisible(q, e)
				}
			case e.NamespaceURI() == scrub.NSVML:
				style, _ := e.Attr("", "style")
				if strings.Contains(strings.ReplaceAll(strings.ToLower(style), " ", ""), "visibility:hidden") {
					obj := scrub.Ancestor(e, func(n markup.Node) bool { return n.LocalName() == "pict" || n.LocalName() == "object" })
					if obj.IsZero() {
						obj = e
					}
					s.cut(InvisibleContent, q, "hidden shape", obj)
				}
			}
		}
	}
}

func (s *scanner) invisible(q *opc.Part, props markup.Node) {
	obj := scrub.Ancestor(props, func(n markup.Node) bool {
		switch l := n.LocalName(); s.d.Kind {
		case scrub.Word:
			return l == "drawing"
		case scrub.Sheet:
			return strings.HasSuffix(l, "Anchor")
		default:
			return isShape(l)
		}
	})
	if obj.IsZero() {
		return
	}
	if s.d.Kind == scrub.Show && animated(s.d.Root(q), obj) {
		s.add(InvisibleContent, q, "animated shape", 1, Referenced, nil)
		return
	}
	s.cut(InvisibleContent, q, "hidden shape", obj)
}

func isShape(local string) bool {
	switch local {
	case "sp", "pic", "graphicFrame", "grpSp", "cxnSp", "contentPart":
		return true
	}
	return false
}

// animated reports whether the timing of a slide targets the shape or one
// inside it.
func animated(root, shape markup.Node) bool {
	ids := map[string]bool{}
	for _, e := range scrub.Elements(shape) {
		if e.LocalName() == "cNvPr" {
			ids[scrub.Val(e, "id")] = true
		}
	}
	for _, e := range scrub.Elements(root) {
		if v, ok := e.Attr("", "spid"); ok && ids[v] {
			return true
		}
	}
	return false
}

// unexamined lists the parts whose content nothing here reads: not XML, not a
// picture or a font, and not what a finding is about.
func unexamined(d *scrub.Doc, items []*item) []string {
	found := map[string]bool{}
	for _, it := range items {
		found[it.Part] = true
	}
	var out []string
	for _, q := range d.Parts() {
		ct := strings.ToLower(q.ContentType())
		if scrub.IsXML(q) || strings.HasPrefix(ct, "image/") || strings.Contains(ct, "font") || found[q.Name()] {
			continue
		}
		out = append(out, q.Name())
	}
	return out
}
