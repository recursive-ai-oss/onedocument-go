package spreadsheet

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// A conditional format or a validation applies to a list of ranges, and the
// relative references of its formulas are those of the first cell of the first
// one (ECMA-376 Part 1, 18.3.1.18).

// rule is one of them.
type rule struct {
	s        *Sheet
	node     markup.Node
	extended bool
	list     bool // a validation, which stands in a dataValidations element
}

func (s *Sheet) rules() []rule {
	var out []rule
	for _, g := range s.conditionalGroups() {
		out = append(out, rule{s: s, node: g.node, extended: g.extended})
	}
	for _, n := range s.validationNodes() {
		out = append(out, rule{s: s, node: n, extended: !n.Is(nsMain, "dataValidation"), list: true})
	}
	return out
}

func (r rule) ranges() []Range {
	if r.extended {
		return parseList(textOf(r.node.Child(nsXM, "sqref")))
	}
	return parseList(attr(r.node, "sqref"))
}

func (r rule) setRanges(list []Range) {
	if r.extended {
		r.node.Child(nsXM, "sqref").SetText(formatList(list))
		return
	}
	setAttr(r.node, "sqref", formatList(list))
}

// formulas calls f with the text of every formula of the rule and stores what
// it returns.
func (r rule) formulas(f func(i int, text string) string) {
	i := 0
	for d := range r.node.Descendants() {
		switch {
		case d.Is(nsMain, "formula"), d.Is(nsMain, "formula1"), d.Is(nsMain, "formula2"), d.Is(nsXM, "f"):
			old := textOf(d)
			if text := f(i, old); text != old {
				d.SetText(text)
			}
			i++
		case d.Is(nsMain, "cfvo") && attr(d, "type") == "formula":
			old := attr(d, "val")
			if text := f(i, old); text != old {
				setAttr(d, "val", text)
			}
			i++
		}
	}
}

// ruleState is a rule as it was before the block moved.
type ruleState struct {
	rule
	old    []Range
	texts  []string
	pieces []Range // where its cells of the block arrive
	source Ref     // the cell of the block that arrives first
	xml    string
}

// gatherRules notes the rules of both sheets.
func (m *transfer) gatherRules() ([]ruleState, error) {
	var out []ruleState
	sheets := []*Sheet{m.src}
	if !m.same() {
		sheets = append(sheets, m.dst)
	}
	for _, s := range sheets {
		for _, r := range s.rules() {
			st := ruleState{rule: r, old: r.ranges()}
			if len(st.old) == 0 {
				continue
			}
			r.formulas(func(_ int, text string) string {
				st.texts = append(st.texts, text)
				return text
			})
			if s == m.src {
				for _, g := range st.old {
					if part, ok := intersect(g, m.from); ok {
						if len(st.pieces) == 0 {
							st.source = part.From
						}
						st.pieces = append(st.pieces, m.offset(part))
					}
				}
			}
			if len(st.pieces) > 0 && (m.cut || !m.same()) {
				keep := len(subtract(st.old, m.from)) > 0
				if !m.cut {
					keep = true
				}
				st.xml = string(r.node.XML())
				if (keep || !m.same()) && (r.extended || m.src.root().Prefix() != m.dst.root().Prefix()) {
					return nil, diag.NewError(diag.ErrUnsupported, "xlsx.rule-not-movable",
						diag.Location{Sheet: s.name, Cell: st.source.String()},
						"a rule of the Excel 2010 extension can only move whole, on its own sheet")
				}
			}
			out = append(out, st)
		}
	}
	return out, nil
}

// ruleText is a formula of a rule as it reads at the cell that is shift away
// from the one it was written for.
func ruleText(text string, from, to Ref) string {
	if out, ok := shiftFormula(text, to.Row-from.Row, to.Column-from.Column); ok {
		return out
	}
	return text
}

func (m *transfer) putRules(rules []ruleState) error {
	for _, r := range rules {
		list := r.old
		if m.cut && r.s == m.src {
			list = subtract(list, m.from)
		}
		if r.s == m.dst {
			list = subtract(list, m.to)
		}
		clone := len(r.pieces) > 0 && (m.cut || !m.same())
		if !m.cut && m.same() {
			list = append(list, r.pieces...)
		}
		if clone && m.same() && len(list) == 0 {
			// The rule moves whole: it is changed where it stands.
			r.setRanges(r.pieces)
			r.formulas(func(i int, _ string) string {
				return m.movedText(ruleText(r.texts[i], r.old[0].From, r.source))
			})
			m.src.changed()
			continue
		}
		if clone {
			if err := m.cloneRule(r); err != nil {
				return err
			}
		}
		switch {
		case slices.Equal(list, r.old):
			continue
		case len(list) == 0:
			r.s.removeExtensible(r.node)
		default:
			r.setRanges(list)
			r.formulas(func(i int, _ string) string {
				text := ruleText(r.texts[i], r.old[0].From, list[0].From)
				if m.cut {
					text, _ = adjustFormula(text, r.s.name, m.edit())
				}
				return text
			})
		}
		r.s.changed()
	}
	return nil
}

// movedText is a formula of a cell of the block as it reads once moved.
func (m *transfer) movedText(text string) string {
	if f, err := calc.Parse(text); err == nil {
		if g, changed := f.Moved(m.edit()); changed {
			return g.Format(calc.Stored())
		}
	}
	return text
}

// cloneRule adds to the destination a copy of a rule for the cells that
// arrive there.
func (m *transfer) cloneRule(r ruleState) error {
	root := m.dst.frame.Root()
	var node markup.Node
	var err error
	if r.list {
		var list markup.Node
		if list, err = ensure(root, worksheetOrder, "dataValidations"); err == nil {
			node, err = list.AppendXML(r.xml)
			recount(list)
		}
	} else if next := childAfter(root, worksheetOrder, "conditionalFormatting"); !next.IsZero() {
		node, err = next.InsertXMLBefore(r.xml)
	} else {
		node, err = root.AppendXML(r.xml)
	}
	if err != nil {
		return err
	}
	c := rule{s: m.dst, node: node, list: r.list}
	c.setRanges(r.pieces)
	c.formulas(func(i int, _ string) string {
		text := ruleText(r.texts[i], r.old[0].From, r.source)
		if m.cut {
			return m.movedText(text)
		}
		return ruleText(text, r.source, r.pieces[0].From)
	})
	m.dst.changed()
	return nil
}

// carriedNote is a note or a thread on its way.
type carriedNote struct {
	at       Ref
	comment  Comment
	textXML  string
	prefix   string
	thread   []ThreadEntry
	resolved bool
}

// gatherNotes takes the notes of the source block, removing them when it is
// cut, and removes those of the destination.
func (m *transfer) gatherNotes() []carriedNote {
	var out []carriedNote
	found := map[Ref]int{}
	add := func(at Ref) *carriedNote {
		i, ok := found[at]
		if !ok {
			i = len(out)
			found[at] = i
			out = append(out, carriedNote{at: at})
		}
		return &out[i]
	}
	for _, c := range m.src.Comments() {
		if m.from.Contains(c.Ref) {
			add(c.Ref).comment = c
		}
	}
	if notes, _ := m.src.comments(); notes != nil && notes.legacy != nil {
		for _, n := range commentNodes(notes.legacy) {
			if at, err := ParseRef(attr(n, "ref")); err == nil && m.from.Contains(at) {
				c := add(at)
				c.textXML, c.prefix = string(n.Child(nsMain, "text").XML()), n.Prefix()
			}
		}
	}
	for _, t := range m.src.Threads() {
		if m.from.Contains(t.Ref) {
			c := add(t.Ref)
			c.thread, c.resolved = t.Entries, t.Resolved
		}
	}
	// Both lists are read before either changes.
	var gone []Ref
	for _, c := range m.dst.Comments() {
		if m.to.Contains(c.Ref) {
			gone = append(gone, c.Ref)
		}
	}
	for _, t := range m.dst.Threads() {
		if m.to.Contains(t.Ref) {
			gone = append(gone, t.Ref)
		}
	}
	if m.cut {
		for _, c := range out {
			m.src.RemoveComment(c.at)
		}
	}
	for _, at := range gone {
		m.dst.RemoveComment(at)
	}
	return out
}

func (m *transfer) putNotes(carried []carriedNote) error {
	for _, c := range carried {
		at := Ref{c.at.Row + m.dRow, c.at.Column + m.dCol}
		if len(c.thread) > 0 {
			for _, e := range c.thread {
				if err := m.dst.AddThreadEntry(at, e); err != nil {
					return err
				}
			}
			if c.resolved {
				m.dst.resolveThread(at)
			}
			continue
		}
		if err := m.dst.SetComment(at, c.comment.Author, c.comment.Text); err != nil {
			return err
		}
		notes, err := m.dst.comments()
		if err != nil {
			return err
		}
		// The text goes over as it was, with its formatting.
		for _, n := range commentNodes(notes.legacy) {
			if strings.EqualFold(attr(n, "ref"), at.String()) && n.Prefix() == c.prefix && c.textXML != "" {
				if _, err := n.Child(nsMain, "text").ReplaceXML(c.textXML); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// resolveThread marks the thread on a cell resolved.
func (s *Sheet) resolveThread(at Ref) {
	notes, _ := s.comments()
	if notes == nil || notes.threads == nil {
		return
	}
	for n := range notes.threads.root().Elements() {
		if strings.EqualFold(attr(n, "ref"), at.String()) {
			if _, reply := n.Attr("", "parentId"); !reply {
				setAttr(n, "done", "1")
				notes.threads.touch()
			}
		}
	}
}
