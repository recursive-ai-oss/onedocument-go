package document

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
)

// This file builds the two lists that fields make from marks in the text: the
// index from XE fields (ECMA-376 Part 1, 17.16.5, INDEX and XE) and the table
// of authorities from TA fields (TOA and TA).

const (
	maxIndexLevels = 9
	maxSeparator   = 64 // bytes of a separator or heading a switch gives
	passimFrom     = 5  // references that \p of a TOA replaces by "passim"
	enDash         = "\u2013"
)

func isListField(fieldType string) bool { return fieldType == "INDEX" || fieldType == "TOA" }

// mark is one XE or TA field and where it stands.
type mark struct {
	code      FieldCode
	paragraph Paragraph // the body paragraph that gives the page
	field     markup.Node
	sequence  int // the number of the \s sequence where the mark stands
}

// marks returns the XE or TA fields in reading order. Those in a footnote or
// endnote are on the page of its reference, those in a text box on the page of
// its anchor; headers, footers and comments have none.
func (u *updater) marks(kind, sequence, bookmark string) ([]mark, bool, error) {
	fields, err := u.d.Fields()
	if err != nil {
		return nil, false, err
	}
	body, err := u.d.Body()
	if err != nil {
		return nil, false, err
	}
	// The elements the bookmark of \b covers.
	var covered map[markup.Node]bool
	if bookmark != "" {
		all, err := u.bookmarks()
		if err != nil {
			return nil, false, err
		}
		b := all[strings.ToLower(bookmark)]
		if b == nil || b.end.IsZero() {
			return nil, false, nil
		}
		covered = map[markup.Node]bool{}
		inside := false
		for n := range body.node.Descendants() {
			switch {
			case n == b.start:
				inside = true
			case n == b.end:
				inside = false
			case inside:
				covered[n] = true
			}
		}
	}
	var notes map[[2]string]markup.Node // the paragraph that refers to a note
	var out []mark
	number := 0
	for _, f := range fields {
		typ := f.Type()
		if sequence != "" && typ == "SEQ" && f.story.kind == BodyStory {
			if a := f.Code().Arguments; len(a) > 0 && strings.EqualFold(a[0], sequence) {
				if n, err := strconv.Atoi(strings.TrimSpace(f.Result())); err == nil {
					number = n
				}
			}
		}
		if typ != kind || f.parent != nil && (f.parent.Type() == "TOC" || isListField(f.parent.Type())) {
			continue
		}
		m := mark{code: f.Code(), field: f.marker(), sequence: number}
		switch f.story.kind {
		case BodyStory, TextBoxStory:
			for n := m.field.Parent(); !n.IsZero(); n = n.Parent() {
				if isW(n, "p") && n.Document() == body.node.Document() {
					m.paragraph = Paragraph{u.d, u.d.main, n}
				}
			}
		case FootnoteStory, EndnoteStory:
			if notes == nil {
				notes = map[[2]string]markup.Node{}
				for p := range body.Paragraphs() {
					for _, it := range p.Items() {
						switch it.Kind {
						case FootnoteReferenceItem:
							notes[[2]string{"footnote", itoa(it.ID())}] = p.node
						case EndnoteReferenceItem:
							notes[[2]string{"endnote", itoa(it.ID())}] = p.node
						}
					}
				}
			}
			m.paragraph = Paragraph{u.d, u.d.main, notes[[2]string{f.story.kind.String(), itoa(f.story.id)}]}
		}
		if m.paragraph.IsZero() || m.paragraph.node.IsZero() || covered != nil && !covered[m.field] {
			continue
		}
		out = append(out, m)
		if len(out) >= maxTOCEntries {
			break
		}
	}
	return out, true, nil
}

// pageRef is one place an entry lists.
type pageRef struct {
	text         string
	bold, italic bool
}

type listOptions struct {
	pageSeparator, rangeSeparator, sequenceSeparator string
	sequence                                         bool
}

func listSwitch(code FieldCode, name, otherwise string) string {
	v, ok := code.Switch(name)
	if !ok {
		return otherwise
	}
	if len(v) > maxSeparator {
		v = strings.ToValidUTF8(v[:maxSeparator], "")
	}
	return v
}

func listOptionsOf(code FieldCode) listOptions {
	_, sequence := code.Switch("s")
	return listOptions{
		pageSeparator:     listSwitch(code, "l", ", "),
		rangeSeparator:    listSwitch(code, "g", enDash),
		sequenceSeparator: listSwitch(code, "d", "-"),
		sequence:          sequence,
	}
}

// addPage records the place of a mark, once for each page. It reports false
// when the page is not known.
func addPage(refs *[]pageRef, seen map[string]int, m mark, o listOptions, pages Pages, marks map[string]*Bookmark, u *updater) bool {
	if pages == nil {
		return false
	}
	first := m.paragraph
	last := first
	if name, ok := m.code.Switch("r"); ok {
		if b := marks[strings.ToLower(name)]; b != nil {
			first = u.markParagraph(b)
			last = first
			if !b.end.IsZero() {
				if p := u.d.paragraphOf(b.story.part, b.end); !p.IsZero() {
					last = p
				}
			}
		}
	}
	text, ok := pageNumber(pages, first, FieldCode{})
	if !ok {
		return false
	}
	prefix := ""
	if o.sequence && m.sequence > 0 {
		prefix = itoa(m.sequence) + o.sequenceSeparator
	}
	text = prefix + text
	if last.node != first.node {
		to, ok := pageNumber(pages, last, FieldCode{})
		if !ok {
			return false
		}
		if prefix+to != text {
			text += o.rangeSeparator + prefix + to
		}
	}
	_, bold := m.code.Switch("b")
	_, italic := m.code.Switch("i")
	if i, ok := seen[text]; ok {
		(*refs)[i].bold = (*refs)[i].bold || bold
		(*refs)[i].italic = (*refs)[i].italic || italic
		return true
	}
	seen[text] = len(*refs)
	*refs = append(*refs, pageRef{text, bold, italic})
	return true
}

// listLine builds the runs of one paragraph of a list.
type listLine struct {
	t tag
	b strings.Builder
}

func (l *listLine) text(s string) {
	if s != "" {
		l.b.WriteString(l.t.el("r", l.t.runContent(s, "t")))
	}
}

func (l *listLine) pages(refs []pageRef, separator string) {
	for i, r := range refs {
		if i > 0 {
			l.text(separator)
		}
		props := ""
		if r.bold {
			props += l.t.el("b", "")
		}
		if r.italic {
			props += l.t.el("i", "")
		}
		if props != "" {
			props = l.t.el("rPr", props)
		}
		l.b.WriteString(l.t.el("r", props+l.t.runContent(r.text, "t")))
	}
}

// sortLetters maps the accented Latin letters to the letter they sort with.
var sortLetters = func() map[rune]rune {
	m := map[rune]rune{}
	for base, accented := range map[rune]string{
		'a': "àáâãäåāăą", 'c': "çćĉċč", 'd': "ďđ", 'e': "èéêëēĕėęě", 'g': "ĝğġģ", 'h': "ĥħ", 'i': "ìíîïĩīĭįı",
		'j': "ĵ", 'k': "ķ", 'l': "ĺļľŀł", 'n': "ñńņň", 'o': "òóôõöøōŏő", 'r': "ŕŗř", 's': "śŝşš", 't': "ţťŧ",
		'u': "ùúûüũūŭůűų", 'w': "ŵ", 'y': "ýÿŷ", 'z': "źżž",
	} {
		for _, r := range accented {
			m[r] = base
		}
	}
	return m
}()

// sortKey orders entries: symbols first, then digits, then letters, without
// regard to case or to accents on Latin letters.
func sortKey(s string) string {
	folded := strings.Map(func(r rune) rune {
		r = unicode.ToLower(r)
		if b, ok := sortLetters[r]; ok {
			return b
		}
		return r
	}, s)
	class := "0"
	if r, _ := utf8.DecodeRuneInString(folded); unicode.IsDigit(r) {
		class = "1"
	} else if unicode.IsLetter(r) {
		class = "2"
	}
	return class + folded
}

func compareText(a, b string) int {
	return cmp.Or(cmp.Compare(sortKey(a), sortKey(b)), cmp.Compare(a, b))
}

// indexEntry is an entry of an index with its subentries.
type indexEntry struct {
	name  string
	subs  map[string]*indexEntry
	refs  []pageRef
	seen  map[string]int
	cross []string // the texts of \t, which stand in place of a page
}

func (e *indexEntry) sorted() []*indexEntry {
	out := make([]*indexEntry, 0, len(e.subs))
	for _, s := range e.subs {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b *indexEntry) int { return compareText(a.name, b.name) })
	return out
}

// entryPath splits the text of an XE field at its colons; "\:" is a colon.
func entryPath(s string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if t := strings.TrimSpace(b.String()); t != "" {
			out = append(out, t)
		}
		b.Reset()
	}
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == ':':
			i++
			b.WriteByte(':')
		case s[i] == ':' && len(out) < maxIndexLevels-1:
			flush()
		default:
			b.WriteByte(s[i])
		}
	}
	flush()
	return out
}

// letterRange reads the value of \p of an index, such as "a--m" or "!--t",
// where "!" stands for what does not begin with a letter.
func letterRange(s string) func(name string) bool {
	from, to, ok := strings.Cut(s, "-")
	to = strings.TrimLeft(to, "-")
	if !ok {
		to = from
	}
	letter := func(s string) string {
		if k := sortKey(s); k[0] == '2' {
			_, n := utf8.DecodeRuneInString(k[1:])
			return k[1 : 1+n]
		}
		return ""
	}
	lo, hi := letter(strings.TrimSpace(from)), letter(strings.TrimSpace(to))
	others := strings.TrimSpace(from) == "!"
	return func(name string) bool {
		l := letter(name)
		if l == "" {
			return others
		}
		return l >= lo && l <= hi
	}
}

// headingText puts the letter of a group where the value of \h has letters.
func headingText(pattern string, letter rune) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsUpper(r):
			return unicode.ToUpper(letter)
		case unicode.IsLower(r):
			return unicode.ToLower(letter)
		}
		return r
	}, pattern)
}

// index builds the paragraphs of an INDEX field. It reports false when the
// field cannot be built: an unsupported switch, a missing bookmark, or a page
// number that is not known.
func (u *updater) index(t tag, code FieldCode, pages Pages) ([]listParagraph, bool, error) {
	for _, s := range code.Switches {
		// \c (columns) and \z (language) change how the list is set, not what
		// it holds.
		if !strings.Contains("bcdefghklprsz*", strings.ToLower(s.Name)) {
			return nil, false, nil
		}
	}
	o := listOptionsOf(code)
	sequence, _ := code.Switch("s")
	bookmark, _ := code.Switch("b")
	found, ok, err := u.marks("XE", sequence, bookmark)
	if !ok || err != nil {
		return nil, false, err
	}
	marks, err := u.bookmarks()
	if err != nil {
		return nil, false, err
	}
	entryType, _ := code.Switch("f")
	keep := func(string) bool { return true }
	if v, ok := code.Switch("p"); ok {
		keep = letterRange(v)
	}
	root := &indexEntry{}
	for _, m := range found {
		// An entry without \f, and an index without one, have the type "i".
		if !strings.EqualFold(listSwitch(m.code, "f", "i"), cmp.Or(entryType, "i")) || len(m.code.Arguments) == 0 {
			continue
		}
		path := entryPath(m.code.Arguments[0])
		if len(path) == 0 || !keep(path[0]) {
			continue
		}
		e := root
		for _, name := range path {
			if e.subs == nil {
				e.subs = map[string]*indexEntry{}
			}
			sub := e.subs[name]
			if sub == nil {
				sub = &indexEntry{name: name, seen: map[string]int{}}
				e.subs[name] = sub
			}
			e = sub
		}
		if text, ok := m.code.Switch("t"); ok {
			if !slices.Contains(e.cross, text) {
				e.cross = append(e.cross, text)
			}
		} else if !addPage(&e.refs, e.seen, m, o, pages, marks, u) {
			return nil, false, nil
		}
	}

	entrySeparator := listSwitch(code, "e", ", ")
	crossSeparator := listSwitch(code, "k", ". ")
	heading, headed := code.Switch("h")
	heading = listSwitch(code, "h", heading)
	_, runIn := code.Switch("r")
	line := func(l *listLine, e *indexEntry) {
		l.text(e.name)
		if len(e.refs) > 0 {
			l.text(entrySeparator)
			l.pages(e.refs, o.pageSeparator)
		}
		for _, c := range e.cross {
			l.text(crossSeparator)
			l.text(c)
		}
	}
	var out []listParagraph
	style := func(name string, content *listLine) error {
		s, err := u.d.Styles().AddBuiltIn(name)
		if err != nil {
			return err
		}
		out = append(out, listParagraph{t.el("pStyle", "", "val", s.ID), content.b.String()})
		return nil
	}
	// walk visits the subentries of e, deepest levels included.
	var walk func(e *indexEntry, level int, visit func(*indexEntry, int) error) error
	walk = func(e *indexEntry, level int, visit func(*indexEntry, int) error) error {
		for _, s := range e.sorted() {
			if err := visit(s, level); err != nil {
				return err
			}
			// entryPath bounds the depth to maxIndexLevels.
			if err := walk(s, level+1, visit); err != nil {
				return err
			}
		}
		return nil
	}
	var group rune
	for _, main := range root.sorted() {
		if headed {
			if k := sortKey(main.name); k[0] == '2' {
				if r, _ := utf8.DecodeRuneInString(k[1:]); r != group {
					group = r
					l := &listLine{t: t}
					l.text(headingText(heading, r))
					if err := style("index heading", l); err != nil {
						return nil, false, err
					}
				}
			}
		}
		l := &listLine{t: t}
		line(l, main)
		if runIn {
			// Subentries follow their entry, after a colon, then semicolons.
			separator := ": "
			_ = walk(main, 2, func(s *indexEntry, _ int) error {
				l.text(separator)
				separator = "; "
				line(l, s)
				return nil
			})
		}
		if err := style("index 1", l); err != nil {
			return nil, false, err
		}
		if runIn {
			continue
		}
		if err := walk(main, 2, func(s *indexEntry, level int) error {
			l := &listLine{t: t}
			line(l, s)
			return style("index "+itoa(level), l)
		}); err != nil {
			return nil, false, err
		}
	}
	if len(out) == 0 {
		l := &listLine{t: t}
		l.text("No index entries found.")
		out = []listParagraph{{"", l.b.String()}}
	}
	return out, true, nil
}

// authorityCategories are Word's names for the first categories of a table of
// authorities; the others are known by their number.
var authorityCategories = [...]string{1: "Cases", "Statutes", "Other Authorities", "Rules", "Treatises",
	"Regulations", "Constitutional Provisions"}

func categoryName(n int) string {
	if n > 0 && n < len(authorityCategories) {
		return authorityCategories[n]
	}
	return strconv.Itoa(n)
}

func categoryOf(code FieldCode, otherwise int) int {
	if v, ok := code.Switch("c"); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			return n
		}
	}
	return otherwise
}

type authority struct {
	category int
	long     string
	refs     []pageRef
	seen     map[string]int
}

// authorities builds the paragraphs of a TOA field, as [updater.index] does
// those of an index. A TA field with only a short citation stands for the entry
// whose long citation another TA gives.
func (u *updater) authorities(t tag, code FieldCode, pages Pages, width Twips) ([]listParagraph, bool, error) {
	for _, s := range code.Switches {
		// \f drops the formatting of the citations, which are written plain.
		if !strings.Contains("bcdefghlps*", strings.ToLower(s.Name)) {
			return nil, false, nil
		}
	}
	o := listOptionsOf(code)
	sequence, _ := code.Switch("s")
	bookmark, _ := code.Switch("b")
	// A short citation may refer to a long one outside the bookmark.
	all, _, err := u.marks("TA", sequence, "")
	if err != nil {
		return nil, false, err
	}
	found, ok, err := u.marks("TA", sequence, bookmark)
	if !ok || err != nil {
		return nil, false, err
	}
	marks, err := u.bookmarks()
	if err != nil {
		return nil, false, err
	}
	type key struct {
		category int
		long     string
	}
	short := map[string]key{}
	for _, m := range all {
		long, _ := m.code.Switch("l")
		if s, ok := m.code.Switch("s"); ok && long != "" {
			if _, taken := short[s]; !taken {
				short[s] = key{categoryOf(m.code, 1), long}
			}
		}
	}
	wanted := categoryOf(code, 0) // 0 lists every category
	entries := map[key]*authority{}
	for _, m := range found {
		long, _ := m.code.Switch("l")
		k := key{categoryOf(m.code, 1), long}
		if long == "" {
			s, _ := m.code.Switch("s")
			var known bool
			if k, known = short[s]; !known {
				continue
			}
		}
		if wanted != 0 && k.category != wanted {
			continue
		}
		e := entries[k]
		if e == nil {
			e = &authority{category: k.category, long: k.long, seen: map[string]int{}}
			entries[k] = e
		}
		if !addPage(&e.refs, e.seen, m, o, pages, marks, u) {
			return nil, false, nil
		}
	}
	sorted := make([]*authority, 0, len(entries))
	for _, e := range entries {
		sorted = append(sorted, e)
	}
	slices.SortFunc(sorted, func(a, b *authority) int {
		return cmp.Or(cmp.Compare(a.category, b.category), compareText(a.long, b.long))
	})

	_, headed := code.Switch("h")
	_, passim := code.Switch("p")
	entrySeparator, stated := code.Switch("e")
	entrySeparator = listSwitch(code, "e", entrySeparator)
	if !stated {
		entrySeparator = "\t"
	}
	var out []listParagraph
	category := -1
	for _, e := range sorted {
		if headed && e.category != category {
			category = e.category
			s, err := u.d.Styles().AddBuiltIn("toa heading")
			if err != nil {
				return nil, false, err
			}
			l := &listLine{t: t}
			l.text(categoryName(category))
			out = append(out, listParagraph{t.el("pStyle", "", "val", s.ID), l.b.String()})
		}
		s, err := u.d.Styles().AddBuiltIn("table of authorities")
		if err != nil {
			return nil, false, err
		}
		props := t.el("pStyle", "", "val", s.ID)
		if !stated {
			props += t.el("tabs", t.el("tab", "", "val", "right", "leader", "dot", "pos", itoa(int(width))))
		}
		l := &listLine{t: t}
		l.text(e.long)
		l.text(entrySeparator)
		if passim && len(e.refs) >= passimFrom {
			l.text("passim")
		} else {
			l.pages(e.refs, o.pageSeparator)
		}
		out = append(out, listParagraph{props, l.b.String()})
	}
	if len(out) == 0 {
		l := &listLine{t: t}
		l.text("No table of authorities entries found.")
		out = []listParagraph{{"", l.b.String()}}
	}
	return out, true, nil
}

// lists rebuilds the indexes and tables of authorities against a layout, nil
// for none. written holds what each was last given, so that moved reports only
// a change since the pass before.
func (u *updater) lists(pages Pages, pass int, written map[int]string) (moved bool, err error) {
	for i := 0; i < maxTOCs; i++ {
		open, err := u.open()
		if err != nil {
			return false, err
		}
		open = slices.DeleteFunc(open, func(f *Field) bool { return !isListField(f.Type()) })
		if i >= len(open) {
			return moved, nil
		}
		f := open[i]
		span, ok := u.span(f)
		if !ok {
			if pass == 1 {
				u.skip(f)
			}
			continue
		}
		t := writer(span.first)
		var paragraphs []listParagraph
		if f.Type() == "INDEX" {
			paragraphs, ok, err = u.index(t, f.Code(), pages)
		} else {
			var width Twips
			if width, err = u.textWidth(span.first); err == nil {
				paragraphs, ok, err = u.authorities(t, f.Code(), pages, width)
			}
		}
		if err != nil {
			return false, err
		}
		if !ok {
			if pass == 1 {
				u.skip(f)
			}
			continue
		}
		var b strings.Builder
		for _, p := range paragraphs {
			b.WriteString(p.props)
			b.WriteString(p.content)
			b.WriteByte('\n')
		}
		if old, done := written[i]; done && old == b.String() {
			continue
		}
		if _, done := written[i]; !done {
			u.report.Updated++
		}
		written[i], moved = b.String(), true
		if err := u.replace(f, span, paragraphs); err != nil {
			return false, err
		}
	}
	open, err := u.open()
	if err != nil {
		return false, err
	}
	n := 0
	for _, f := range open {
		if isListField(f.Type()) {
			if n++; n > maxTOCs {
				u.skip(f)
			}
		}
	}
	return moved, nil
}
