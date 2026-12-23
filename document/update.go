package document

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
)

// Pages says where the content of a laid-out document lands. The result of the
// layout package is one.
type Pages interface {
	// PageCount is the number of pages.
	PageCount() int
	// PageLabel is the number, as it prints, of the page on which the
	// w:p element starts, and false for a paragraph that is on no page.
	PageLabel(paragraph markup.Node) (string, bool)
}

// UpdateOptions chooses how [Document.UpdateFields] works.
type UpdateOptions struct {
	// Paginate lays the document out as it stands. It is called after the
	// text of the fields has changed, and again while page numbers move. Nil
	// leaves PAGE, NUMPAGES, PAGEREF and tables of contents with page numbers
	// as they are.
	Paginate func(*Document) (Pages, error)
}

// SkippedField is a field that [Document.UpdateFields] left as it was although
// it is not locked.
type SkippedField struct {
	// Type is the name of the field, such as "DATE".
	Type string
	// Instruction is its code.
	Instruction string
}

// UpdateReport says what [Document.UpdateFields] did.
type UpdateReport struct {
	// Updated counts the fields and tables of contents whose result was
	// computed, whether or not it changed.
	Updated int
	// Skipped lists the fields that were left as they were, in document order.
	Skipped []SkippedField
}

// Bounds on what one update computes from an untrusted file.
const (
	maxTOCs       = 16
	maxTOCEntries = 20_000
	maxRefTargets = 2000
	maxRefText    = 4 << 20 // bytes written by all REF fields
	maxPagePasses = 3
)

// tocMark begins the names of the bookmarks that entries of a table of contents
// lead to.
const tocMark = "_Toc"

type updater struct {
	d      *Document
	opts   UpdateOptions
	report UpdateReport
	// skipped holds the fields reported so far, by their first element.
	skipped map[markup.Node]bool
}

// UpdateFields computes the results of the SEQ, REF, TOC, INDEX and TOA fields
// and, with [UpdateOptions.Paginate], of PAGE, NUMPAGES and PAGEREF (ECMA-376 Part 1,
// 17.16.5), with their \# and \* switches in US English. No clock is read. A locked field keeps its result, and so does what
// stands in it; a field of another type, or one that uses a switch that is not
// supported, keeps its result and is listed in the report. A PAGE field in a
// header or footer is left alone, since it shows a different number on each
// page.
//
// A table of contents is rebuilt from the outline levels of the paragraphs (\o,
// \u), from named styles (\t) or from the captions of a sequence (\c), with the
// styles "toc 1" to "toc 9" and bookmarks on what the entries lead to.
//
// An index is built from the XE fields with its switches \b, \d, \e, \f,
// \g, \h, \k, \l, \p, \r and \s; \c (columns) and \z (language) are accepted
// and change nothing, and sections around the field stay as they are. Entries
// sort with symbols before digits before letters, ignoring case and the accents
// of Latin letters. A table of authorities is built from the TA fields with \b,
// \c (every category without it), \d, \e, \g, \h, \l, \p and \s; \f is
// accepted, citations being written without formatting. Either needs
// [UpdateOptions.Paginate] when it lists page numbers, and is otherwise left as
// it is and listed in the report.
func (d *Document) UpdateFields(opts UpdateOptions) (UpdateReport, error) {
	u := &updater{d: d, opts: opts, skipped: map[markup.Node]bool{}}
	for _, step := range []func() error{u.sequences, u.tables, u.references, u.pageFields} {
		if err := step(); err != nil {
			return u.report, err
		}
	}
	return u.report, nil
}

func (u *updater) skip(f *Field) {
	if n := f.marker(); !u.skipped[n] {
		u.skipped[n] = true
		u.report.Skipped = append(u.report.Skipped, SkippedField{Type: f.Type(), Instruction: f.Instruction()})
	}
}

// open returns the fields that may be updated: not locked, and neither in a
// locked field nor in the result of one that copies its content from
// elsewhere.
func (u *updater) open() ([]*Field, error) {
	all, err := u.d.Fields()
	if err != nil {
		return nil, err
	}
	// A parent comes before its children.
	shut := map[*Field]bool{}
	var out []*Field
	for _, f := range all {
		p := f.parent
		closed := p != nil && (shut[p] || p.Locked() || copiesContent(p.Type()))
		shut[f] = closed
		if !closed && !f.Locked() && (f.Simple() || !f.end.IsZero()) {
			out = append(out, f)
		}
	}
	return out, nil
}

func copiesContent(fieldType string) bool {
	switch fieldType {
	case "TOC", "INDEX", "TOA", "REF", "PAGEREF":
		return true
	}
	return false
}

// set writes a result, leaving a field that already shows it untouched.
func (u *updater) set(f *Field, text string) (changed bool, err error) {
	if f.Dirty() {
		if err := f.SetDirty(false); err != nil {
			return false, err
		}
	}
	if f.Result() == text && (f.Simple() || !f.sep.IsZero()) {
		return false, nil
	}
	return true, f.SetResult(text)
}

// fieldSwitches are the formatting switches of a field code (ECMA-376 Part 1,
// 17.16.4).
func fieldSwitches(code FieldCode) wordfield.Switches {
	var s wordfield.Switches
	for _, sw := range code.Switches {
		switch sw.Name {
		case "#":
			s.Numeric = sw.Value
		case "@":
			s.Date = sw.Value
		case "*":
			s.General = append(s.General, sw.Value)
		}
	}
	return s
}

func formatFieldNumber(n int, code FieldCode) string {
	return wordfield.Format(wordfield.Number(float64(n)), fieldSwitches(code))
}

// headingLevel is the outline level of the paragraph from 1, or 0 for body
// text.
func headingLevel(p Paragraph) int {
	if level := p.Format().OutlineLevel; level >= 0 && level < 9 {
		return level + 1
	}
	return 0
}

// sequences numbers the SEQ fields (ECMA-376 Part 1, 17.16.5.59). Each kind of
// story counts on its own.
func (u *updater) sequences() error {
	fields, err := u.open()
	if err != nil {
		return err
	}
	fields = slices.DeleteFunc(fields, func(f *Field) bool { return f.Type() != "SEQ" })
	if len(fields) == 0 {
		return nil
	}
	// For \s: how many headings of each level or above stand before a
	// paragraph.
	before := map[markup.Node][10]int{}
	body, err := u.d.Body()
	if err != nil {
		return err
	}
	var seen [10]int
	for p := range body.Paragraphs() {
		if level := headingLevel(p); level > 0 {
			for l := level; l <= 9; l++ {
				seen[l]++
			}
		}
		before[p.node] = seen
	}
	type key struct {
		story StoryKind
		name  string
	}
	type counter struct{ value, chapter int }
	counters := map[key]*counter{}
	// The values are all worked out before any is written.
	values := make([]string, len(fields))
	known := make([]bool, len(fields))
	for i, f := range fields {
		code := f.Code()
		if len(code.Arguments) == 0 {
			continue
		}
		k := key{f.story.kind, strings.ToLower(code.Arguments[0])}
		c := counters[k]
		if c == nil {
			c = &counter{}
			counters[k] = c
		}
		if v, ok := code.Switch("s"); ok {
			if level, err := strconv.Atoi(v); err == nil && level >= 1 && level <= 9 {
				p := u.d.paragraphOf(f.story.part, f.marker())
				if n := before[p.node][level]; n != c.chapter {
					c.value, c.chapter = 0, n
				}
			}
		}
		if v, ok := code.Switch("r"); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				continue // the number of a bookmark
			}
			c.value = n
		} else if _, repeat := code.Switch("c"); !repeat {
			c.value++
		}
		values[i], known[i] = formatFieldNumber(c.value, code), true
		if _, hidden := code.Switch("h"); hidden {
			if _, formatted := code.Switch("*"); !formatted {
				values[i] = ""
			}
		}
	}
	for i, f := range fields {
		if !known[i] {
			u.skip(f)
			continue
		}
		if _, err := u.set(f, values[i]); err != nil {
			return err
		}
		u.report.Updated++
	}
	return nil
}

// bookmarks returns the bookmarks by their names in lower case.
func (u *updater) bookmarks() (map[string]*Bookmark, error) {
	all, err := u.d.Bookmarks()
	if err != nil {
		return nil, err
	}
	out := make(map[string]*Bookmark, len(all))
	for _, b := range all {
		if k := strings.ToLower(b.Name); out[k] == nil {
			out[k] = b
		}
	}
	return out, nil
}

// references writes the REF fields (ECMA-376 Part 1, 17.16.5.45).
func (u *updater) references() error {
	fields, err := u.open()
	if err != nil {
		return err
	}
	fields = slices.DeleteFunc(fields, func(f *Field) bool { return f.Type() != "REF" })
	if len(fields) == 0 {
		return nil
	}
	marks, err := u.bookmarks()
	if err != nil {
		return err
	}
	texts := map[string]string{}
	written := 0
	for _, f := range fields {
		code := f.Code()
		var mark *Bookmark
		if len(code.Arguments) > 0 {
			mark = marks[strings.ToLower(code.Arguments[0])]
		}
		if mark == nil || mark.end.IsZero() {
			u.skip(f)
			continue
		}
		unsupported := false
		numbered := false
		for _, s := range code.Switches {
			switch strings.ToLower(s.Name) {
			case "h", "*", "#", "@":
			case "n":
				numbered = true
			default:
				unsupported = true
			}
		}
		if unsupported {
			u.skip(f)
			continue
		}
		var text string
		if numbered {
			label, ok := u.markParagraph(mark).ListLabel()
			if !ok {
				u.skip(f)
				continue
			}
			text = strings.TrimRight(label.Text, ".")
		} else {
			k := strings.ToLower(mark.Name)
			t, ok := texts[k]
			if !ok {
				if len(texts) >= maxRefTargets {
					u.skip(f)
					continue
				}
				t = mark.Text()
				texts[k] = t
			}
			text = t
		}
		text = wordfield.Format(wordfield.Text(text), fieldSwitches(code))
		if written += len(text); written > maxRefText {
			u.skip(f)
			continue
		}
		if _, err := u.set(f, text); err != nil {
			return err
		}
		u.report.Updated++
	}
	return nil
}

// markParagraph is the paragraph in which the bookmark starts, or the one that
// follows a mark between paragraphs.
func (u *updater) markParagraph(b *Bookmark) Paragraph {
	if p := u.d.paragraphOf(b.story.part, b.start); !p.IsZero() {
		return p
	}
	for n := b.start.NextElement(); !n.IsZero(); n = n.NextElement() {
		if isW(n, "p") {
			return Paragraph{u.d, b.story.part, n}
		}
	}
	return Paragraph{}
}

// pageFields writes PAGE, NUMPAGES, PAGEREF and the lists that hold page
// numbers, and lays the document out again while that moves them.
func (u *updater) pageFields() error {
	written := map[int]string{} // the lists, see lists
	for pass := 1; pass <= maxPagePasses; pass++ {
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
			switch f.Type() {
			case "PAGEREF", "NUMPAGES":
				wanted = append(wanted, f)
			case "PAGE":
				if k := f.story.kind; k != HeaderStory && k != FooterStory {
					wanted = append(wanted, f)
				}
			case "SEQ", "REF", "TOC", "INDEX", "TOA", "XE", "TC", "TA", "RD": // done, or marks without a result
			default:
				if pass == 1 {
					u.skip(f)
				}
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
			return err
		}
		pages, err := u.opts.Paginate(u.d)
		if err != nil {
			return err
		}
		marks, err := u.bookmarks()
		if err != nil {
			return err
		}
		moved := false
		for _, f := range wanted {
			code := f.Code()
			var text string
			ok := false
			switch code.Type {
			case "NUMPAGES":
				text, ok = formatFieldNumber(pages.PageCount(), code), true
			case "PAGE":
				text, ok = pageNumber(pages, u.d.paragraphOf(f.story.part, f.marker()), code)
			case "PAGEREF":
				_, relative := code.Switch("p")
				if len(code.Arguments) > 0 && !relative {
					if mark := marks[strings.ToLower(code.Arguments[0])]; mark != nil {
						text, ok = pageNumber(pages, u.markParagraph(mark), code)
					}
				}
			}
			if !ok {
				u.skip(f)
				continue
			}
			changed, err := u.set(f, text)
			if err != nil {
				return err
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
			moved = moved || changed
		}
		if !moved {
			return nil
		}
	}
	return nil
}

// pageNumber is the page of the paragraph as the field writes it: as the
// section prints it, unless the field names a format.
func pageNumber(pages Pages, p Paragraph, code FieldCode) (string, bool) {
	if p.IsZero() {
		return "", false
	}
	label, ok := pages.PageLabel(p.node)
	if !ok {
		return "", false
	}
	if n, err := strconv.Atoi(label); err == nil {
		return formatFieldNumber(n, code), true
	}
	return label, true
}

// tocEntry is one line of a table of contents.
type tocEntry struct {
	p     Paragraph
	level int
	label string
	text  string
}

type tocSpec struct {
	code     FieldCode
	from, to int // outline levels, none if from is 0
	styles   map[string]int
	caption  string
}

// levelRange reads "1-3" (ECMA-376 Part 1, 17.16.5.68).
func levelRange(s string) (from, to int) {
	a, b, ok := strings.Cut(s, "-")
	from, _ = strconv.Atoi(strings.TrimSpace(a))
	to = from
	if ok {
		to, _ = strconv.Atoi(strings.TrimSpace(b))
	}
	if from < 1 || to < from {
		return 1, 9
	}
	return from, min(to, 9)
}

func readTOCSpec(code FieldCode) (tocSpec, bool) {
	s := tocSpec{code: code, styles: map[string]int{}}
	outline := false
	for _, sw := range code.Switches {
		switch strings.ToLower(sw.Name) {
		case "o":
			s.from, s.to = levelRange(sw.Value)
		case "u":
			outline = true
		case "t":
			parts := strings.FieldsFunc(sw.Value, func(r rune) bool { return r == ',' || r == ';' })
			for i := 0; i+1 < len(parts); i += 2 {
				if n, err := strconv.Atoi(strings.TrimSpace(parts[i+1])); err == nil && n >= 1 && n <= 9 {
					s.styles[strings.ToLower(strings.TrimSpace(parts[i]))] = n
				}
			}
		case "c":
			s.caption = sw.Value
		case "h", "n", "p", "z", "w", "x", "*":
		default:
			return s, false
		}
	}
	if s.from == 0 && (outline || len(s.styles) == 0 && s.caption == "") {
		s.from, s.to = 1, 9
	}
	return s, true
}

// tables rebuilds the tables of contents.
func (u *updater) tables() error {
	for i := 0; i < maxTOCs; i++ {
		fields, err := u.open()
		if err != nil {
			return err
		}
		var tocs []*Field
		for _, f := range fields {
			if f.Type() == "TOC" {
				tocs = append(tocs, f)
			}
		}
		if i >= len(tocs) {
			return nil
		}
		if err := u.table(tocs[i]); err != nil {
			return err
		}
	}
	return nil
}

// entries collects what a table of contents lists, leaving out the paragraphs
// of the tables of contents themselves.
func (u *updater) entries(spec tocSpec) ([]tocEntry, error) {
	body, err := u.d.Body()
	if err != nil {
		return nil, err
	}
	fields, err := u.d.Fields()
	if err != nil {
		return nil, err
	}
	// The paragraphs that hold the sequence asked for, and where each table of
	// contents begins and ends.
	captioned := map[markup.Node]bool{}
	begins, ends := map[markup.Node]bool{}, map[markup.Node]bool{}
	for _, f := range fields {
		switch f.Type() {
		case "SEQ":
			if a := f.Code().Arguments; spec.caption != "" && len(a) > 0 && strings.EqualFold(a[0], spec.caption) {
				captioned[u.d.paragraphOf(f.story.part, f.marker()).node] = true
			}
		case "TOC", "INDEX", "TOA":
			if !f.Simple() && !f.end.IsZero() {
				begins[u.d.paragraphOf(f.story.part, f.begin).node] = true
				ends[u.d.paragraphOf(f.story.part, f.end).node] = true
			}
		}
	}
	styles := u.d.Styles()
	var out []tocEntry
	inside := false
	for p := range body.Paragraphs() {
		if begins[p.node] {
			inside = true
		}
		if inside {
			inside = !ends[p.node]
			continue
		}
		level := 0
		if l := headingLevel(p); spec.from > 0 && l >= spec.from && l <= spec.to {
			level = l
		}
		if len(spec.styles) > 0 {
			if s, ok := styles.ByID(p.StyleID()); ok && spec.styles[strings.ToLower(s.Name)] > 0 {
				level = spec.styles[strings.ToLower(s.Name)]
			}
		}
		if captioned[p.node] {
			level = 1
		}
		if level == 0 {
			continue
		}
		e := tocEntry{p: p, level: level, text: strings.Join(strings.Fields(p.Text()), " ")}
		if e.text == "" {
			continue
		}
		if label, ok := p.ListLabel(); ok && label.Format != "bullet" {
			e.label = label.Text
		}
		out = append(out, e)
		if len(out) >= maxTOCEntries {
			break
		}
	}
	return out, nil
}

// anchor returns the name of the bookmark on a heading that entries lead to,
// adding one if it has none.
func (u *updater) anchor(p Paragraph, taken map[string]bool, id, serial *int) (string, error) {
	for n := range p.node.Descendants() {
		if isW(n, "bookmarkStart") && strings.HasPrefix(attrS(n, "name"), tocMark) {
			return attrS(n, "name"), nil
		}
	}
	var name string
	for name == "" || taken[strings.ToLower(name)] {
		*serial++
		s := strconv.Itoa(*serial)
		name = tocMark + strings.Repeat("0", max(0, 9-len(s))) + s
	}
	taken[strings.ToLower(name)] = true
	*id++
	t := writer(p.node)
	start := t.el("bookmarkStart", "", "id", itoa(*id), "name", name)
	var err error
	if pPr := p.node.Child(nsW, "pPr"); !pPr.IsZero() {
		_, err = pPr.InsertXMLAfter(start)
	} else if first := p.node.FirstElement(); !first.IsZero() {
		_, err = first.InsertXMLBefore(start)
	} else {
		_, err = p.node.AppendXML(start)
	}
	if err != nil {
		return "", err
	}
	_, err = p.node.AppendXML(t.el("bookmarkEnd", "", "id", itoa(*id)))
	return name, err
}

// tocStyle returns the id of the style of a level, adding Word's if the
// document has none.
func (u *updater) tocStyle(level int) (string, error) {
	s, err := u.d.Styles().AddBuiltIn("toc " + itoa(level))
	return s.ID, err
}

// textWidth is the room between the margins in the section of the paragraph.
func (u *updater) textWidth(p markup.Node) (Twips, error) {
	sections, err := u.d.Sections()
	if err != nil {
		return 0, err
	}
	body, err := u.d.Body()
	if err != nil {
		return 0, err
	}
	index := 0
	for n := range body.blockNodes() {
		if n == p {
			break
		}
		if isW(n, "p") && !child(child(n, "pPr"), "sectPr").IsZero() {
			index++
		}
	}
	at := sections[min(index, len(sections)-1)]
	setup := at.Setup()
	return max(setup.Width-setup.Margins.Left-setup.Margins.Right-setup.Margins.Gutter, 1440), nil
}

// table rebuilds one table of contents. Its field must run over whole
// paragraphs that stand beside each other; anything else is left and reported.
func (u *updater) table(f *Field) error {
	spec, supported := readTOCSpec(f.Code())
	omitFrom, omitTo := 10, 0
	if v, ok := spec.code.Switch("n"); ok {
		omitFrom, omitTo = 1, 9
		if v != "" {
			omitFrom, omitTo = levelRange(v)
		}
	}
	span, ok := u.span(f)
	if !ok || span.sect != "" || !supported || u.opts.Paginate == nil && (omitFrom > 1 || omitTo < 9) {
		u.skip(f)
		return nil
	}
	first := span.first
	entries, err := u.entries(spec)
	if err != nil {
		return err
	}
	width, err := u.textWidth(first)
	if err != nil {
		return err
	}
	marks, err := u.bookmarks()
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	for name := range marks {
		taken[name] = true
	}
	id, err := u.d.maxMarkID()
	if err != nil {
		return err
	}
	anchors := make([]string, len(entries))
	styleIDs := map[int]string{}
	serial := 0
	for i, e := range entries {
		if anchors[i], err = u.anchor(e.p, taken, &id, &serial); err != nil {
			return err
		}
		if styleIDs[e.level] == "" {
			if styleIDs[e.level], err = u.tocStyle(e.level); err != nil {
				return err
			}
		}
	}

	t := writer(first)
	fldChar := func(kind string) string { return t.el("r", t.el("fldChar", "", "fldCharType", kind)) }
	instr := func(code string) string {
		return t.el("r", "<"+t.p+`:instrText xml:space="preserve">`+markup.Escape(code)+"</"+t.p+":instrText>")
	}
	separator, stated := spec.code.Switch("p")
	separatorRun := t.el("r", t.el("tab", ""))
	if stated {
		separatorRun = t.el("r", t.runContent(separator, "t"))
	}
	_, linked := spec.code.Switch("h")
	var paragraphs []listParagraph
	for i, e := range entries {
		numbered := e.level < omitFrom || e.level > omitTo
		props := t.el("pStyle", "", "val", styleIDs[e.level])
		if numbered && !stated {
			props += t.el("tabs", t.el("tab", "", "val", "right", "leader", "dot", "pos", itoa(int(width))))
		}
		content := ""
		if e.label != "" {
			content = t.el("r", t.runContent(e.label+"\t", "t"))
		}
		content += t.el("r", t.runContent(e.text, "t"))
		if numbered {
			content += separatorRun + fldChar("begin") + instr(" PAGEREF "+anchors[i]+` \h `) + fldChar("separate") +
				t.el("r", t.runContent("1", "t")) + fldChar("end")
		}
		if linked {
			content = t.el("hyperlink", content, "anchor", anchors[i], "history", "1")
		}
		paragraphs = append(paragraphs, listParagraph{props, content})
	}
	if len(entries) == 0 {
		paragraphs = []listParagraph{{"", t.el("r", t.runContent("No table of contents entries found.", "t"))}}
	}

	if err := u.replace(f, span, paragraphs); err != nil {
		return err
	}
	u.report.Updated++
	return nil
}

// fieldSpan is the run of whole paragraphs a field to be rebuilt stands in.
type fieldSpan struct {
	first, last markup.Node
	between     []markup.Node
	// sect holds the section properties of the paragraph before the end of
	// the field, which closes the section the list is set in.
	sect string
}

// span reports where a field stands, and false unless it runs over whole
// paragraphs beside each other that a rebuilt list can take the place of.
func (u *updater) span(f *Field) (fieldSpan, bool) {
	var s fieldSpan
	if f.Simple() || f.sep.IsZero() {
		return s, false
	}
	first := u.d.paragraphOf(f.story.part, f.begin).node
	last := u.d.paragraphOf(f.story.part, f.end).node
	if first.IsZero() || last.IsZero() || first.Parent() != last.Parent() || f.begin.Parent().Parent() != first || f.end.Parent().Parent() != last {
		return s, false
	}
	var between []markup.Node
	if first != last {
		n := first.NextElement()
		for ; !n.IsZero() && n != last; n = n.NextElement() {
			between = append(between, n)
		}
		if n.IsZero() || !child(child(first, "pPr"), "sectPr").IsZero() {
			return s, false
		}
		for i, b := range between {
			if sect := child(child(b, "pPr"), "sectPr"); !sect.IsZero() {
				if i < len(between)-1 {
					return s, false
				}
				s.sect = string(sect.XML())
			}
		}
	}

	s.first, s.last, s.between = first, last, between
	return s, true
}

// listParagraph is a paragraph of a rebuilt list: what its properties hold and
// its runs.
type listParagraph struct{ props, content string }

// replace gives the field of the span the paragraphs as its result.
func (u *updater) replace(f *Field, span fieldSpan, list []listParagraph) error {
	first, last, between := span.first, span.last, span.between
	t := writer(first)
	fldChar := func(kind string) string { return t.el("r", t.el("fldChar", "", "fldCharType", kind)) }
	begin := fldChar("begin") + t.el("r", t.instrText(" "+f.Instruction()+" ")) + fldChar("separate")
	paragraphs := make([]string, len(list))
	for i, p := range list {
		if i == 0 {
			p.content = begin + p.content
		}
		if i == len(list)-1 {
			p.props += span.sect
		}
		if p.props != "" {
			p.props = t.el("pPr", p.props)
		}
		paragraphs[i] = t.el("p", p.props+p.content)
	}
	var err error
	// What follows the end of the field stays in its paragraph, and what stands
	// before its start in one of its own.
	if err := runAfter(f.end); err != nil {
		return err
	}
	endRun := f.end.Parent()
	if prev := f.begin.PrevElement(); !prev.IsZero() && !isW(prev, "rPr") {
		if err := runAfter(prev); err != nil {
			return err
		}
	}
	beginRun := f.begin.Parent()
	var head []markup.Node
	for c := range first.Elements() {
		if c == beginRun {
			break
		}
		if !isW(c, "pPr") {
			head = append(head, c)
		}
	}
	headProps := ""
	if pPr := first.Child(nsW, "pPr"); !pPr.IsZero() && child(pPr, "sectPr").IsZero() {
		headProps = string(pPr.XML())
	}
	old := slices.Clone(between)
	if first != last {
		for c := beginRun; !c.IsZero(); c = c.NextElement() {
			old = append(old, c)
		}
		for c := range last.Elements() {
			if !isW(c, "pPr") {
				old = append(old, c)
			}
			if c == endRun {
				break
			}
		}
	} else {
		for c := beginRun; !c.IsZero(); c = c.NextElement() {
			old = append(old, c)
			if c == endRun {
				break
			}
		}
	}
	if err := u.d.release(f.story.part, old); err != nil {
		return err
	}
	endXML := fldChar("end")
	for _, n := range old {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	// The end goes back first in what is left of its paragraph.
	if first == last {
		var rest []markup.Node
		for c := range last.Elements() {
			if !isW(c, "pPr") && !slices.Contains(head, c) {
				rest = append(rest, c)
			}
		}
		if len(rest) > 0 {
			_, err = rest[0].InsertXMLBefore(endXML)
		} else {
			_, err = last.AppendXML(endXML)
		}
	} else if pPr := last.Child(nsW, "pPr"); !pPr.IsZero() {
		_, err = pPr.InsertXMLAfter(endXML)
	} else if c := last.FirstElement(); !c.IsZero() {
		_, err = c.InsertXMLBefore(endXML)
	} else {
		_, err = last.AppendXML(endXML)
	}
	if err != nil {
		return err
	}
	if len(head) > 0 && first == last {
		kept, err := last.InsertXMLBefore(t.el("p", headProps))
		if err != nil {
			return err
		}
		for _, c := range head {
			if err := kept.AppendChild(c); err != nil {
				return err
			}
		}
	}
	for _, p := range paragraphs {
		if _, err := last.InsertXMLBefore(p); err != nil {
			return err
		}
	}
	// A first paragraph that held nothing but the start of the field goes.
	if first != last && !slices.ContainsFunc(slices.Collect(first.Elements()), func(c markup.Node) bool { return !isW(c, "pPr") }) {
		if err := first.Remove(); err != nil {
			return err
		}
	}
	return nil
}
