package inspect

import (
	"regexp"
	"strings"

	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func (s *scanner) wordParts() []*opc.Part {
	var out []*opc.Part
	for _, q := range s.d.Parts() {
		if r := s.d.Root(q); !r.IsZero() && r.NamespaceURI() == scrub.NSW {
			out = append(out, q)
		}
	}
	return out
}

// commentAnchors removes the places in the text that comments are attached to.
func (s *scanner) commentAnchors() {
	for _, q := range s.wordParts() {
		for _, e := range scrub.Elements(s.d.Root(q)) {
			if e.NamespaceURI() != scrub.NSW {
				continue
			}
			switch e.LocalName() {
			case "commentRangeStart", "commentRangeEnd", "commentReference", "annotationRef":
				scrub.Cut(e)
			}
		}
	}
}

// The fields that show content stored elsewhere (ECMA-376 Part 1, 17.16.5).
var linkingField = regexp.MustCompile(`(?i)^\s*(INCLUDEPICTURE|INCLUDETEXT|LINK|DDE|DDEAUTO)\b`)

func (s *scanner) word() {
	styles := s.wordStyles()
	stories := map[*opc.Part]bool{}
	for _, q := range s.wordParts() {
		var code strings.Builder
		for _, e := range scrub.Elements(s.d.Root(q)) {
			rsids := 0
			for a := range e.Attrs() {
				if a.Name.Space == scrub.NSW && strings.HasPrefix(a.Name.Local, "rsid") {
					rsids++
					local := a.Name.Local
					s.add(PersonalInformation, q, "editing-session ids", 1, "", func() []string { e.RemoveAttr(scrub.NSW, local); return nil })
				}
			}
			if e.LocalName() == "collapsed" && e.NamespaceURI() == nsW15 {
				s.cut(CollapsedHeadings, q, "collapsed heading", e)
			}
			if e.LocalName() == "dataBinding" {
				s.cut(CustomXML, q, "data binding", e)
			}
			if e.LocalName() == "r" && (e.NamespaceURI() == scrub.NSW || e.NamespaceURI() == nsMath) {
				s.hiddenRun(q, e, styles)
			}
			if e.NamespaceURI() != scrub.NSW {
				continue
			}
			switch l := e.LocalName(); l {
			case "ins", "del", "moveFrom", "moveTo", "cellIns", "cellDel", "cellMerge", "numberingChange",
				"rPrChange", "pPrChange", "sectPrChange", "tblPrChange", "tblPrExChange", "trPrChange", "tcPrChange", "tblGridChange":
				s.add(Revisions, q, "tracked change", 1, "", func() []string { resolveLeft(e); return nil })
			case "vanish":
				// The mark of a paragraph is shown again rather than removed.
				if p := e.Parent(); p.LocalName() == "rPr" && p.Parent().LocalName() == "pPr" && on(e) {
					s.add(HiddenText, q, "hidden paragraph mark", 1, "", func() []string { scrub.Cut(e); return nil })
				}
			case "customXml", "smartTag":
				s.wrapper(q, e)
			case "docVar":
				s.cut(Properties, q, "document variable", e)
			case "rsids":
				s.cut(PersonalInformation, q, "editing-session ids", e)
			case "permStart":
				if scrub.Val(e, "ed") != "" {
					s.add(PersonalInformation, q, "editing permission for a named user", 1, Referenced, nil)
				}
			case "mailMerge":
				s.add(ExternalLinks, q, "mail-merge data source", 1, "", func() []string {
					var ids []string
					for _, n := range scrub.Elements(e) {
						if id, ok := n.Attr(scrub.NSR, "id"); ok {
							ids = append(ids, id)
						}
					}
					scrub.Cut(e)
					for _, id := range ids {
						s.d.DropRel(q, id)
					}
					return nil
				})
			case "attachedTemplate":
				id, _ := e.Attr(scrub.NSR, "id")
				if rels := s.d.Rels(q); rels != nil {
					if rel, ok := rels.ByID(id); ok && rel.External {
						s.add(RemoteTemplates, q, "attached template", 1, "", func() []string { s.d.DropRel(q, id); return nil })
					}
				}
			case "headerReference", "footerReference":
				id, _ := e.Attr(scrub.NSR, "id")
				story := s.d.Target(q, id)
				if story != nil && shows(s.d.Root(story)) {
					n := 1
					if stories[story] {
						n = 0
					}
					stories[story] = true
					s.add(HeadersFooters, story, "header or footer", n, "", func() []string {
						texts := textsOf(s.d.Root(story))
						s.d.DropRel(q, id)
						return texts
					})
				}
			case "instrText":
				code.WriteString(e.Text())
			case "fldChar":
				if linkingField.MatchString(code.String()) {
					s.add(LinkedContent, q, "linked field", 1, "", nil)
				}
				code.Reset()
			case "fldSimple":
				if linkingField.MatchString(scrub.Val(e, "instr")) {
					s.add(LinkedContent, q, "linked field", 1, "", nil)
				}
			}
		}
	}
}

// shows reports whether a header or footer has anything in it.
func shows(root markup.Node) bool {
	for _, e := range scrub.Elements(root) {
		switch e.LocalName() {
		case "t", "instrText", "delText":
			if e.Text() != "" {
				return true
			}
		case "drawing", "pict", "object", "sym", "fldSimple":
			return true
		}
	}
	return false
}

// wrapper removes a custom XML or smart tag element from around content.
func (s *scanner) wrapper(q *opc.Part, e markup.Node) {
	for a := range e.Attrs() {
		if a.Name.Space == markup.XMLNSNamespace {
			s.add(CustomXML, q, "markup around content", 1, Unsupported, nil)
			return
		}
	}
	s.add(CustomXML, q, "markup around content", 1, "", func() []string {
		for _, name := range []string{"customXmlPr", "smartTagPr"} {
			if p := e.Child(scrub.NSW, name); !p.IsZero() {
				_ = p.Remove()
			}
		}
		_ = e.Unwrap()
		return nil
	})
}

// resolveLeft accepts a change the document model did not reach, as in the
// glossary or a style (ECMA-376 Part 1, 17.13.5).
func resolveLeft(e markup.Node) {
	if !scrub.Attached(e) {
		return
	}
	switch l := e.LocalName(); {
	case l == "ins" || l == "moveTo":
		if e.FirstElement().IsZero() || e.Unwrap() != nil {
			_ = e.Remove()
		}
	case (l == "del" || l == "moveFrom") && (e.Parent().LocalName() == "trPr"):
		if row := e.Parent().Parent(); row.LocalName() == "tr" {
			_ = row.Remove()
		}
	default:
		_ = e.Remove()
	}
}

func on(e markup.Node) bool {
	switch scrub.Val(e, "val") {
	case "0", "false", "off":
		return false
	}
	return true
}

// hiding reports what run properties say about hiding: whether they say
// anything, and what.
func hiding(rPr markup.Node) (set, hidden bool) {
	for _, name := range []string{"vanish", "specVanish"} {
		if e := rPr.Child(scrub.NSW, name); !e.IsZero() {
			set = true
			hidden = hidden || on(e)
		}
	}
	return set, hidden
}

type styleSheet struct {
	seen             map[markup.Node]bool // paragraphs whose hidden text is noted
	byID             map[string]markup.Node
	defaultParagraph string
	defaultHidden    bool
}

func (s *scanner) wordStyles() *styleSheet {
	st := &styleSheet{byID: map[string]markup.Node{}, seen: map[markup.Node]bool{}}
	for _, q := range s.d.Related(s.d.Pkg.MainPart(), "styles") {
		root := s.d.Root(q)
		_, st.defaultHidden = hiding(root.Child(scrub.NSW, "docDefaults").Child(scrub.NSW, "rPrDefault").Child(scrub.NSW, "rPr"))
		for _, e := range scrub.Find(root, scrub.NSW, "style") {
			id := scrub.Val(e, "styleId")
			st.byID[id] = e
			if scrub.Val(e, "type") == "paragraph" && (scrub.Val(e, "default") == "1" || scrub.Val(e, "default") == "true") {
				st.defaultParagraph = id
			}
		}
	}
	return st
}

// hides follows a style and those it is based on for a hiding property.
func (st *styleSheet) hides(id string) (set, hidden bool) {
	for range 64 {
		e, ok := st.byID[id]
		if !ok {
			break
		}
		if set, hidden = hiding(e.Child(scrub.NSW, "rPr")); set {
			return set, hidden
		}
		id = scrub.Val(e.Child(scrub.NSW, "basedOn"), "val")
	}
	return false, false
}

// hidden applies the order of the style hierarchy: direct formatting wins, and
// otherwise the toggle property is combined over the table, paragraph and
// character styles (ECMA-376 Part 1, 17.7.3).
func (st *styleSheet) hidden(run markup.Node) bool {
	rPr := run.Child(scrub.NSW, "rPr")
	if set, hidden := hiding(rPr); set {
		return hidden
	}
	ancestor := func(local string) markup.Node {
		return scrub.Ancestor(run, func(n markup.Node) bool { return n.Is(scrub.NSW, local) })
	}
	paragraph := scrub.Val(ancestor("p").Child(scrub.NSW, "pPr").Child(scrub.NSW, "pStyle"), "val")
	if paragraph == "" {
		paragraph = st.defaultParagraph
	}
	ids := []string{paragraph, scrub.Val(rPr.Child(scrub.NSW, "rStyle"), "val"),
		scrub.Val(ancestor("tbl").Child(scrub.NSW, "tblPr").Child(scrub.NSW, "tblStyle"), "val")}
	any, result := false, false
	for _, id := range ids {
		if set, hidden := st.hides(id); set {
			any, result = true, result != hidden
		}
	}
	if any {
		return result
	}
	return st.defaultHidden
}

func (s *scanner) hiddenRun(q *opc.Part, run markup.Node, styles *styleSheet) {
	if !styles.hidden(run) {
		return
	}
	if scrub.Ancestor(run, func(n markup.Node) bool { return n.Is(scrub.NSW, "del") }) != (markup.Node{}) {
		return // a tracked deletion, not hidden text
	}
	for c := range run.Elements() {
		if l := c.LocalName(); l == "fldChar" || l == "instrText" {
			s.add(HiddenText, q, "hidden part of a field", 1, Unsupported, nil)
			return
		}
	}
	if p := run.Parent(); p.IsZero() || run.FirstElement().IsZero() {
		return
	}
	paragraph := scrub.Ancestor(run, func(n markup.Node) bool { return n.LocalName() == "p" })
	it := s.add(HiddenText, q, "hidden text", 1, "", func() []string {
		scrub.Cut(run)
		return nil
	})
	// The text of the hidden runs of a paragraph is looked for as one.
	if styles.seen[paragraph] {
		return
	}
	styles.seen[paragraph] = true
	var text strings.Builder
	for c := range paragraph.Descendants() {
		if c.Is(scrub.NSW, "r") && styles.hidden(c) {
			text.WriteString(c.Child(scrub.NSW, "t").Text())
		}
	}
	it.texts = append(it.texts, text.String())
}
