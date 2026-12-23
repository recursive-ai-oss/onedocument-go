package document

// Indexes and tables of authorities as layout builds them: by the same code as
// [Document.UpdateFields], without changing the document.

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/fieldhook"
	"recursiveai.org/go/onedocument/markup"
)

// computedSequences are the sequence numbers a list reads where they are not
// written to the document first.
func (u *updater) computedSequences() map[markup.Node]int {
	if !u.readOnly {
		return nil
	}
	return u.engine().sequences()
}

// listStyle returns the paragraph properties that give an entry of a list its
// built-in style. An update adds the style to a document that lacks it; layout
// does without, and indents the levels of an index itself.
func (u *updater) listStyle(t tag, name string) (string, error) {
	if !u.readOnly {
		s, err := u.d.Styles().AddBuiltIn(name)
		if err != nil {
			return "", err
		}
		return t.el("pStyle", "", "val", s.ID), nil
	}
	if s, ok := u.d.Styles().Lookup(name, ParagraphStyle); ok {
		return t.el("pStyle", "", "val", s.ID), nil
	}
	if level, err := strconv.Atoi(strings.TrimPrefix(name, "index ")); err == nil && level > 1 {
		return t.el("ind", "", "left", itoa(220*(level-1))), nil
	}
	return "", nil
}

// List implements [fieldhook.Engine].
func (e *fieldEngine) List(instr string, pages fieldhook.Pages, width int) (string, bool) {
	u := &updater{d: e.d, cached: e, readOnly: true}
	e.load()
	t := tag{"w"}
	code := ParseFieldCode(instr)
	var list []listParagraph
	var ok bool
	var err error
	switch code.Type {
	case "INDEX":
		list, ok, err = u.index(t, code, pages)
	case "TOA":
		list, ok, err = u.authorities(t, code, pages, Twips(width))
	}
	if !ok || err != nil {
		return "", false
	}
	var b strings.Builder
	for _, p := range list {
		if p.props != "" {
			p.props = t.el("pPr", p.props)
		}
		b.WriteString(t.el("p", p.props+p.content))
	}
	return b.String(), true
}

// HeaderRuns implements [fieldhook.Engine].
func (e *fieldEngine) HeaderRuns() []markup.Node {
	stories, err := e.d.Stories()
	if err != nil {
		return nil
	}
	var out []markup.Node
	for _, s := range stories {
		if s.kind != HeaderStory && s.kind != FooterStory {
			continue
		}
		for _, f := range e.d.fields(s) {
			if f.Type() != "STYLEREF" {
				continue
			}
			for _, m := range e.Styled(f.marker(), f.splice()) {
				if !m.Run.IsZero() {
					out = append(out, m.Run)
				}
			}
		}
	}
	return out
}
