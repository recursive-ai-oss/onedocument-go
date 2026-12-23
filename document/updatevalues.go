package document

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/internal/fieldhook"
	"recursiveai.org/go/onedocument/markup"
)

// engine returns the field engine over the document as it stands.
func (u *updater) engine() *fieldEngine {
	if u.cached == nil {
		u.cached = newFieldEngine(u.d, fieldhook.Env{Time: u.opts.Time, FileName: u.opts.FileName})
		u.cached.load()
	}
	return u.cached
}

// needsPages reports a field whose value, or that of a field in its code,
// depends on where content lands.
func (u *updater) needsPages(f *Field) bool {
	switch code := f.Code(); code.Type {
	case "PAGE", "NUMPAGES", "PAGEREF", "SECTIONPAGES":
		return true
	case "NOTEREF":
		return u.notesRestartPerPage()
	}
	return slices.ContainsFunc(f.nested, func(h nestedField) bool { return u.needsPages(h.f) })
}

func (u *updater) notesRestartPerPage() bool {
	sections, err := u.d.Sections()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(sections, func(s *Section) bool { return s.FootnoteNumbering().Restart == "eachPage" })
}

func inHeader(f *Field) bool {
	k := f.story.kind
	return k == HeaderStory || k == FooterStory
}

// values writes the fields that do not wait for the layout, each after the
// fields in its code and otherwise in the order they stand, so that a formula
// sees what the cells above it now say.
func (u *updater) values() error {
	fields, err := u.open()
	if err != nil {
		return err
	}
	open := make(map[*Field]bool, len(fields))
	for _, f := range fields {
		open[f] = true
	}
	// Fields nest no deeper than maxFieldDepth.
	var visit func(f *Field) error
	visit = func(f *Field) error {
		if !open[f] {
			return nil
		}
		open[f] = false
		for _, h := range f.nested {
			if err := visit(h.f); err != nil {
				return err
			}
		}
		code := ParseFieldCode(f.splice())
		if !computedTypes[code.Type] || code.Type == "SEQ" || u.needsPages(f) {
			return nil
		}
		if code.Type == "NOTEREF" {
			return u.noteRef(f, code, nil)
		}
		return u.value(f, code)
	}
	for _, f := range fields {
		if err := u.stop.Step(); err != nil {
			return err
		}
		if err := visit(f); err != nil {
			return err
		}
	}
	return nil
}

// value computes one field with the engine and writes it.
func (u *updater) value(f *Field, code FieldCode) error {
	v, status := u.engine().compute(f, code)
	if status != fieldhook.Computed {
		u.skip(f)
		return nil
	}
	changed, err := u.set(f, v.Text)
	if err != nil {
		return err
	}
	u.report.Updated++
	if v.Font != "" && changed {
		return f.setResultFont(v.Font)
	}
	return nil
}

// setResultFont sets the runs of the result in a font.
func (f *Field) setResultFont(name string) error {
	var nodes []markup.Node
	if f.Simple() {
		for c := range f.simple.Elements() {
			nodes = append(nodes, c)
		}
	} else {
		for n := f.sep.Parent().NextElement(); !n.IsZero() && n != f.end.Parent(); n = n.NextElement() {
			nodes = append(nodes, n)
		}
	}
	font := Font{Name: Set(name)}
	p := f.d.paragraphOf(f.story.part, f.marker())
	for _, n := range nodes {
		if isW(n, "r") {
			if err := (Run{p, n}).SetFormat(RunProperties{ASCII: font, HighANSI: font, ComplexScript: font}); err != nil {
				return err
			}
		}
	}
	return nil
}

// noteRef writes a NOTEREF field: the mark of the note in a bookmark
// (ECMA-376 Part 1, 17.16.5). pages is nil unless notes restart on each page.
func (u *updater) noteRef(f *Field, code FieldCode, pages Pages) error {
	if len(code.Arguments) == 0 || !switchesAllowed(code, "fhp") {
		u.skip(f)
		return nil
	}
	note, ok := u.engine().Note(f.marker(), code.Arguments[0])
	if !ok {
		u.skip(f)
		return nil
	}
	text := note.Mark
	if text == "" {
		text = u.engine().noteMark(note.Reference, pages)
	}
	if _, relative := code.Switch("p"); relative {
		text = "below"
		if note.Above {
			text = "above"
		}
	}
	if text == "" {
		u.skip(f)
		return nil
	}
	if _, err := u.set(f, text); err != nil {
		return err
	}
	u.report.Updated++
	return nil
}

// noteMark is the number of a note reference of the body (ECMA-376 Part 1,
// 17.11). All are numbered on first use.
func (e *fieldEngine) noteMark(reference markup.Node, pages Pages) string {
	if e.numbers != nil {
		return e.numbers[reference]
	}
	e.numbers = map[markup.Node]string{}
	sections, err := e.d.Sections()
	if err != nil || len(sections) == 0 {
		return ""
	}
	type count struct {
		next, section int
		page          string
	}
	var counts [2]count
	for _, p := range e.paras {
		for _, it := range p.Items() {
			if it.Kind != FootnoteReferenceItem && it.Kind != EndnoteReferenceItem {
				continue
			}
			ref := it.Node()
			if v, ok := attr(ref, "customMarkFollows"); ok && onOff(v) {
				continue
			}
			index := min(e.sectionOf(p.node), len(sections)-1)
			c, n := &counts[0], sections[index].FootnoteNumbering()
			if it.Kind == EndnoteReferenceItem {
				c, n = &counts[1], sections[index].EndnoteNumbering()
			}
			page := ""
			if n.Restart == "eachPage" && pages != nil {
				page, _ = pages.PageLabel(p.node)
			}
			if c.next == 0 || n.Restart == "eachSect" && index != c.section || page != c.page {
				c.next = max(1, min(n.Start, 1<<20))
			}
			c.section, c.page = index, page
			e.numbers[ref] = formatNumber(c.next, n.Format)
			c.next++
		}
	}
	return e.numbers[reference]
}

// pageFields writes the fields that wait for the layout and builds indexes and
// tables of authorities, and lays the document out again while that moves them.
func (u *updater) pageFields() error {
	written := map[int]string{} // the lists, see lists
	for pass := 1; pass <= maxPagePasses; pass++ {
		if err := u.stop.Err(); err != nil {
			return err
		}
		fields, err := u.d.Fields()
		if err != nil {
			return err
		}
		open, err := u.open()
		if err != nil {
			return err
		}
		// Unlike other fields, the page numbers inside a table of contents are
		// computed.
		for _, f := range fields {
			if p := f.parent; p != nil && p.Type() == "TOC" && f.Type() == "PAGEREF" && !p.Locked() && !f.Locked() && !f.end.IsZero() {
				open = append(open, f)
			}
		}
		var wanted []*Field
		for _, f := range open {
			switch kind := f.Type(); {
			case kind == "PAGE" || kind == "NUMPAGES" || kind == "PAGEREF" || kind == "SECTIONPAGES" || computedTypes[kind] && kind != "SEQ" && u.needsPages(f):
				switch {
				case !inHeader(f) || kind == "NUMPAGES" || kind == "PAGEREF":
					wanted = append(wanted, f)
				case kind != "PAGE" && pass == 1:
					u.skip(f)
				}
			case computedTypes[kind] || isListField(kind) || kind == "TOC" || kind == "XE" || kind == "TC" || kind == "TA" || kind == "RD":
				// Done, or a mark without a result.
			case pass == 1:
				u.skip(f)
			}
		}
		listed := slices.ContainsFunc(open, func(f *Field) bool { return isListField(f.Type()) })
		if len(wanted) == 0 && !listed {
			return nil
		}
		if u.opts.Paginate == nil {
			for _, f := range wanted {
				u.skip(f)
			}
			// A list without page numbers can still be built.
			_, err := u.lists(nil, pass, written)
			u.cached = nil
			return err
		}
		pages, err := u.opts.Paginate(u.d)
		if err != nil {
			return err
		}
		// Numbers that restart on each page follow the new pages.
		u.engine().numbers = nil
		moved := false
		// A field follows the one whose code holds it: backwards, the inner
		// ones are written first.
		for _, f := range slices.Backward(wanted) {
			changed, ok, err := u.pageValue(f, pages)
			if err != nil {
				return err
			}
			if !ok {
				u.skip(f)
				continue
			}
			moved = moved || changed
			if pass == 1 {
				u.report.Updated++
			}
		}
		// Last, since rebuilding them replaces the elements of fields.
		if listed {
			changed, err := u.lists(pages, pass, written)
			if err != nil {
				return err
			}
			u.cached = nil
			moved = moved || changed
		}
		if !moved {
			return nil
		}
	}
	return nil
}

// pageValue computes and writes one field from the pages. ok is false where it
// cannot.
func (u *updater) pageValue(f *Field, pages Pages) (changed, ok bool, err error) {
	code := ParseFieldCode(f.splice())
	at := u.d.paragraphOf(f.story.part, f.marker())
	var text string
	switch code.Type {
	case "NUMPAGES":
		text, ok = formatFieldNumber(pages.PageCount(), code), true
	case "PAGE":
		text, ok = pageNumber(pages, at, code)
	case "SECTIONPAGES":
		if s, has := pages.(interface{ SectionPages(int) int }); has {
			if n := s.SectionPages(u.engine().sectionOf(at.node)); n > 0 {
				text, ok = formatFieldNumber(n, code), true
			}
		}
	case "PAGEREF":
		text, ok = u.pageRef(at, code, pages)
	default:
		// A field whose code holds one that waited for the pages, or a
		// NOTEREF where notes restart on each page. It is counted by the
		// caller, not here.
		before, result := u.report.Updated, f.Result()
		if code.Type == "NOTEREF" {
			err = u.noteRef(f, code, pages)
		} else {
			err = u.value(f, code)
		}
		ok = u.report.Updated > before
		u.report.Updated = before
		return f.Result() != result, ok, err
	}
	if !ok {
		return false, false, nil
	}
	changed, err = u.set(f, text)
	return changed, true, err
}

// pageRef is the page of a bookmark, or with \p where it is as seen from the
// field (ECMA-376 Part 1, 17.16.5).
func (u *updater) pageRef(at Paragraph, code FieldCode, pages Pages) (string, bool) {
	if len(code.Arguments) == 0 {
		return "", false
	}
	e := u.engine()
	mark := e.marks[strings.ToLower(code.Arguments[0])]
	if mark == nil {
		return "", false
	}
	target := e.markParagraph(mark)
	text, ok := pageNumber(pages, target, code)
	if _, relative := code.Switch("p"); !ok || !relative {
		return text, ok
	}
	there, _ := pages.PageLabel(target.node)
	if here, placed := pages.PageLabel(at.node); !placed || here != there {
		return "on page " + text, true
	}
	if e.order[target.node] <= e.order[at.node] {
		return "above", true
	}
	return "below", true
}
