package document

// The fields that refer to other places of the document: SEQ, REF, STYLEREF,
// NOTEREF and formulas over table cells.

import (
	"sort"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/fieldhook"
	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
)

// sequences numbers the SEQ fields (ECMA-376 Part 1, 17.16.5). Each kind of
// story counts on its own, and a copy of a field, as in a table of contents,
// does not count.
func (e *fieldEngine) sequences() map[markup.Node]int {
	if e.seq != nil {
		return e.seq
	}
	e.load()
	e.seq = map[markup.Node]int{}
	// For \s: how many headings of each level or above stand before a
	// paragraph.
	var before map[markup.Node][10]int
	headings := func() {
		before = map[markup.Node][10]int{}
		var seen [10]int
		for _, p := range e.paras {
			if level := headingLevel(p); level > 0 {
				for l := level; l <= 9; l++ {
					seen[l]++
				}
			}
			before[p.node] = seen
		}
	}
	type key struct {
		story StoryKind
		name  string
	}
	type counter struct{ value, chapter int }
	counters := map[key]*counter{}
	for _, f := range e.fields {
		if f.Type() != "SEQ" || copied(f) {
			continue
		}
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
				if before == nil {
					headings()
				}
				p := e.d.paragraphOf(f.story.part, f.marker())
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
		e.seq[f.marker()] = c.value
	}
	return e.seq
}

// copied reports a field that stands in the result of one that copies content.
func copied(f *Field) bool {
	for c := f; c.parent != nil; c = c.parent {
		if p := c.parent; !c.inCode && copiesContent(p.Type()) {
			return true
		}
	}
	return false
}

// ref computes a REF field (ECMA-376 Part 1, 17.16.5): the text of a bookmark,
// or the number of its paragraph.
func (e *fieldEngine) ref(f *Field, code FieldCode) (string, fieldhook.Status) {
	if len(code.Arguments) == 0 {
		return "", fieldhook.Stored
	}
	mark := e.marks[strings.ToLower(code.Arguments[0])]
	if mark == nil {
		return "", fieldhook.Missing
	}
	if mark.end.IsZero() || !switchesAllowed(code, "hnprw") {
		return "", fieldhook.Stored
	}
	at := e.d.paragraphOf(f.story.part, f.marker())
	target := e.markParagraph(mark)
	_, relative := code.Switch("p")
	position := "below"
	if e.order[target.node] <= e.order[at.node] {
		position = "above"
	}
	for _, kind := range []string{"n", "r", "w"} {
		if _, ok := code.Switch(kind); ok {
			number, ok := e.listNumber(target, at, kind)
			if !ok {
				return "", fieldhook.Stored
			}
			if relative {
				number += " " + position
			}
			return number, fieldhook.Computed
		}
	}
	if relative {
		return position, fieldhook.Computed
	}
	k := strings.ToLower(mark.Name)
	text, ok := e.refs[k]
	if !ok {
		if len(e.refs) >= maxRefTargets {
			return "", fieldhook.Stored
		}
		if e.refs == nil {
			e.refs = map[string]string{}
		}
		text = e.bookmarkText(mark)
		e.refs[k] = text
	}
	if e.written += len(text); e.written > maxRefText {
		return "", fieldhook.Stored
	}
	return text, fieldhook.Computed
}

// bookmarkText is the text of a bookmark, with the sequence numbers in it as
// they are computed rather than as stored.
func (e *fieldEngine) bookmarkText(mark *Bookmark) string {
	text := mark.Text()
	// Only what the bookmark covers is read: a document may have many
	// references and many fields, too many to try each with each.
	story := mark.story.d.flattened(mark.story.node)
	start, ok := story.at[mark.start]
	if !ok {
		return text
	}
	end, ok := story.at[mark.end]
	if !ok {
		end = len(story.nodes)
	}
	inside := func(n markup.Node) bool {
		at, ok := story.at[n]
		return ok && at > start && at < end && isW(n.Parent(), "r")
	}
	sequence := func(f *Field) {
		if f == nil || f.Type() != "SEQ" || f.story.part != mark.story.part || closed(f) || f.Result() == "" {
			return
		}
		// A simple field is inside where its runs are.
		from, to := f.begin, f.end
		if f.Simple() {
			if r := f.simple.FirstElement(); !r.IsZero() {
				from = r.FirstElement()
				if isW(from, "rPr") {
					from = from.NextElement()
				}
				to = from
			}
		}
		if !inside(from) || !inside(to) {
			return
		}
		if v, status := e.compute(f, f.Code()); status == fieldhook.Computed {
			text = strings.Replace(text, f.Result(), v.Text, 1)
		}
	}
	// A simple field in which the bookmark starts, then what starts in it.
	for n := mark.start.Parent(); !n.IsZero(); n = n.Parent() {
		if isW(n, "fldSimple") {
			sequence(e.byMarker[n])
		}
	}
	for _, n := range story.nodes[min(start+1, end):end] {
		sequence(e.byMarker[n])
	}
	return text
}

// bookmarked returns the content of the runs a bookmark encloses.
func bookmarked(mark *Bookmark) []markup.Node {
	story := mark.story.d.flattened(mark.story.node)
	start, ok := story.at[mark.start]
	if !ok {
		return nil
	}
	var out []markup.Node
	for _, n := range story.nodes[start+1:] {
		if n == mark.end {
			break
		}
		if isW(n.Parent(), "r") {
			out = append(out, n)
		}
	}
	return out
}

// markParagraph is the paragraph in which the bookmark starts, or the one that
// follows a mark between paragraphs.
func (e *fieldEngine) markParagraph(b *Bookmark) Paragraph {
	if p := e.d.paragraphOf(b.story.part, b.start); !p.IsZero() {
		return p
	}
	for n := b.start.NextElement(); !n.IsZero(); n = n.NextElement() {
		if isW(n, "p") {
			return Paragraph{e.d, b.story.part, n}
		}
	}
	return Paragraph{}
}

// chainLink is a numbered paragraph at one level of a list.
type chainLink struct {
	node  markup.Node
	label string
}

// chain returns the numbered paragraph and those it is under, outermost first.
// For a paragraph without a number it returns those of the numbered paragraph
// before it, which is where Word sees a relative reference from.
func (e *fieldEngine) chain(p Paragraph) []chainLink {
	if e.chains == nil {
		e.chains = map[markup.Node][]chainLink{}
		last := map[int]*[9]chainLink{}
		var before []chainLink
		for _, q := range e.paras {
			l, ok := q.ListLabel()
			if !ok || l.Level < 0 || l.Level > 8 {
				e.chains[q.node] = before
				continue
			}
			at := last[l.NumID]
			if at == nil {
				at = &[9]chainLink{}
				last[l.NumID] = at
			}
			at[l.Level] = chainLink{q.node, l.Text}
			clear(at[l.Level+1:])
			var chain []chainLink
			for _, link := range at[:l.Level+1] {
				if !link.node.IsZero() {
					chain = append(chain, link)
				}
			}
			e.chains[q.node] = chain
			before = chain
		}
	}
	return e.chains[p.node]
}

// listNumber writes the number of a list paragraph as the \n (its own), \r (as
// seen from another paragraph) and \w (in full) switches ask, without trailing
// periods.
func (e *fieldEngine) listNumber(p, from Paragraph, kind string) (string, bool) {
	label, ok := p.ListLabel()
	if !ok {
		return "", false
	}
	trim := func(s string) string { return strings.TrimRight(s, ".") }
	if kind == "n" {
		return trim(label.Text), true
	}
	// A label whose pattern names the first level is already in full.
	if level := e.d.lists().level(label.NumID, label.Level); label.Level == 0 || level != nil && strings.Contains(level.Text, "%1") {
		return trim(label.Text), true
	}
	chain := e.chain(p)
	if len(chain) == 0 {
		return trim(label.Text), true
	}
	shared := 0
	if kind == "r" {
		other := e.chain(from)
		for shared < len(chain)-1 && shared < len(other) && other[shared].node == chain[shared].node {
			shared++
		}
	}
	var b strings.Builder
	for _, link := range chain[shared:] {
		b.WriteString(link.label)
	}
	return trim(b.String()), true
}

// styleNamed finds the paragraph or character style a STYLEREF names: by name,
// by id, or by a heading level.
func (e *fieldEngine) styleNamed(name string) (Style, bool) {
	if n, err := strconv.Atoi(name); err == nil && n >= 1 && n <= 9 {
		name = "heading " + name
	}
	var byID Style
	found := false
	for s := range e.d.Styles().All() {
		if s.Type != ParagraphStyle && s.Type != CharacterStyle {
			continue
		}
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
		if s.ID == name {
			byID, found = s, true
		}
	}
	return byID, found
}

// Styled implements [fieldhook.Engine].
func (e *fieldEngine) Styled(id markup.Node, instr string) []fieldhook.Match {
	e.load()
	f := e.byMarker[id]
	if f == nil || closed(f) {
		return nil
	}
	return e.matches(f, ParseFieldCode(instr))
}

// matches returns the texts of the body in the style a STYLEREF field names,
// as the field writes them.
func (e *fieldEngine) matches(f *Field, code FieldCode) []fieldhook.Match {
	if len(code.Arguments) == 0 || !switchesAllowed(code, "lnprtw") {
		return nil
	}
	at := e.d.paragraphOf(f.story.part, f.marker())
	kind := ""
	for _, k := range []string{"n", "r", "w"} {
		if _, ok := code.Switch(k); ok {
			kind = k
		}
	}
	switches := fieldSwitches(code)
	key := strings.Join([]string{strings.ToLower(code.Arguments[0]), kind, switches.Numeric, switches.Date, strings.Join(switches.General, " ")}, "\x00")
	// A number as seen from the field differs from field to field.
	if out, ok := e.styled[key]; ok && kind != "r" {
		return out
	}
	if len(e.styled) >= maxStyleRefs || e.scanned > maxScanned {
		return nil
	}
	style, ok := e.styleNamed(code.Arguments[0])
	if !ok {
		return nil
	}
	var out []fieldhook.Match
	add := func(p Paragraph, run markup.Node, text string) {
		text = strings.TrimSpace(text)
		if text == "" || len(out) >= maxStyled {
			return
		}
		if kind != "" {
			if text, ok = e.listNumber(p, at, kind); !ok {
				return
			}
		}
		out = append(out, fieldhook.Match{Paragraph: p.node, Run: run, Text: wordfield.Format(wordfield.Text(text), switches)})
	}
	e.scanned += len(e.paras)
	for _, p := range e.paras {
		if style.Type == ParagraphStyle {
			if own := p.StyleID(); own == style.ID || own == "" && style.Default {
				add(p, markup.Node{}, p.Text())
			}
			continue
		}
		var stretch strings.Builder
		var first markup.Node
		for r := range p.Runs() {
			if r.StyleID() == style.ID {
				if first.IsZero() {
					first = r.node
				}
				if stretch.Len() < maxFieldText {
					stretch.WriteString(r.Text())
				}
				continue
			}
			if !first.IsZero() {
				add(p, first, stretch.String())
				first = markup.Node{}
				stretch.Reset()
			}
		}
		if !first.IsZero() {
			add(p, first, stretch.String())
		}
	}
	if e.styled == nil {
		e.styled = map[string][]fieldhook.Match{}
	}
	e.styled[key] = out
	return out
}

// styleRef computes a STYLEREF field of the body: the nearest text in the style
// before it, else after it, and with \l the other way round. In a header or
// footer the text depends on the page, which layout works out.
func (e *fieldEngine) styleRef(f *Field, code FieldCode) (string, fieldhook.Status) {
	if f.story.kind != BodyStory {
		return "", fieldhook.Stored
	}
	matches := e.matches(f, code)
	if len(matches) == 0 {
		return "", fieldhook.Stored
	}
	at := e.order[e.d.paragraphOf(f.story.part, f.marker()).node]
	// The matches stand in the order of the body.
	first := sort.Search(len(matches), func(i int) bool { return e.order[matches[i].Paragraph] > at })
	before, after := first-1, -1
	if first < len(matches) {
		after = first
	}
	_, last := code.Switch("l")
	pick := before
	if last && after >= 0 || pick < 0 {
		pick = after
	}
	if _, relative := code.Switch("p"); relative {
		if pick == before {
			return "above", fieldhook.Computed
		}
		return "below", fieldhook.Computed
	}
	return matches[pick].Text, fieldhook.Computed
}

// noteTarget is the note reference a bookmark holds.
type noteTarget struct {
	ref  markup.Node
	mark string // its own mark, "" for a number
}

func (e *fieldEngine) noteIn(mark *Bookmark) noteTarget {
	k := strings.ToLower(mark.Name)
	if t, ok := e.notes[k]; ok || len(e.notes) >= maxRefTargets {
		return t
	}
	var t noteTarget
	nodes := bookmarked(mark)
	for i, n := range nodes {
		if !isW(n, "footnoteReference") && !isW(n, "endnoteReference") {
			continue
		}
		t.ref = n
		if v, ok := attr(n, "customMarkFollows"); ok && onOff(v) {
			for _, next := range nodes[i+1:] {
				if isW(next, "t") {
					t.mark = next.Text()
					break
				}
			}
		}
		break
	}
	if e.notes == nil {
		e.notes = map[string]noteTarget{}
	}
	e.notes[k] = t
	return t
}

// Note implements [fieldhook.Engine].
func (e *fieldEngine) Note(id markup.Node, bookmark string) (fieldhook.Note, bool) {
	e.load()
	f := e.byMarker[id]
	mark := e.marks[strings.ToLower(bookmark)]
	if f == nil || closed(f) || mark == nil || mark.end.IsZero() {
		return fieldhook.Note{}, false
	}
	t := e.noteIn(mark)
	if t.ref.IsZero() {
		return fieldhook.Note{}, false
	}
	at := e.d.paragraphOf(f.story.part, f.marker())
	return fieldhook.Note{Reference: t.ref, Mark: t.mark, Above: e.order[e.markParagraph(mark).node] <= e.order[at.node]}, true
}

// sectionOf returns the index of the section a paragraph of the body is in.
func (e *fieldEngine) sectionOf(p markup.Node) int {
	if e.sections == nil {
		e.sections = map[markup.Node]int{}
		if body, err := e.d.Body(); err == nil {
			index := 0
			for n := range body.blockNodes() {
				e.sections[n] = index
				if isW(n, "p") && !child(child(n, "pPr"), "sectPr").IsZero() {
					index++
				}
			}
		}
	}
	// The block of the body that holds the paragraph.
	for n := p; !n.IsZero(); n = n.Parent() {
		if index, ok := e.sections[n]; ok {
			return index
		}
	}
	return 0
}

// formulaRefs gives the formula of a field the numbers of its bookmarks and of
// the cells of the table it stands in.
type formulaRefs struct {
	e *fieldEngine
	f *Field
}

// cellNumber reads a cell as a number, leaving out a currency or percent sign.
func cellNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	negative := strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")")
	s = strings.Trim(s, "()$€£¥% \u00a0")
	if t, ok := strings.CutPrefix(s, "-$"); ok {
		s = "-" + t
	}
	v, ok := wordfield.ParseNumber(s)
	if negative {
		v = -v
	}
	return v, ok
}

func (r formulaRefs) Bookmark(name string) (float64, bool) {
	mark := r.e.marks[strings.ToLower(name)]
	if mark == nil || mark.end.IsZero() {
		return 0, false
	}
	return cellNumber(mark.Text())
}

// maxCells bounds the cells of a table that formulas read.
const maxCells = 10_000

func (r formulaRefs) Cells(from, to string) ([]float64, bool) {
	var cell markup.Node
	for n := r.f.marker().Parent(); !n.IsZero(); n = n.Parent() {
		if isW(n, "tc") {
			cell = n
			break
		}
	}
	if cell.IsZero() {
		return nil, false
	}
	var table markup.Node
	for n := cell.Parent(); !n.IsZero(); n = n.Parent() {
		if isW(n, "tbl") {
			table = n
			break
		}
	}
	if table.IsZero() {
		return nil, false
	}
	// Cells are named by their place in the row: A1 is the first of the first.
	var rows [][]markup.Node
	row, column, total := -1, -1, 0
	for _, tr := range (Table{r.e.d, r.f.story.part, table}).rowNodes() {
		cells := cellNodes(tr)
		if total += len(cells); total > maxCells {
			return nil, false
		}
		for i, c := range cells {
			if c == cell {
				row, column = len(rows), i
			}
		}
		rows = append(rows, cells)
	}
	if row < 0 {
		return nil, false
	}
	text := func(c markup.Node) string {
		var b strings.Builder
		for p := range (container{r.e.d, r.f.story.part, c}).Paragraphs() {
			b.WriteString(p.Text())
		}
		return strings.TrimSpace(b.String())
	}
	var out []float64
	// Towards one side: the numbers next to the cell, up to the first cell that
	// is none. A blank neighbour counts as 0.
	walk := func(dr, dc int) ([]float64, bool) {
		for i := 1; ; i++ {
			y, x := row+i*dr, column+i*dc
			if y < 0 || y >= len(rows) || x < 0 || x >= len(rows[y]) {
				return out, true
			}
			s := text(rows[y][x])
			if v, ok := cellNumber(s); ok {
				out = append(out, v)
			} else if s == "" && i == 1 {
				out = append(out, 0)
			} else {
				return out, true
			}
		}
	}
	switch from {
	case "ABOVE":
		return walk(-1, 0)
	case "BELOW":
		return walk(1, 0)
	case "LEFT":
		return walk(0, -1)
	case "RIGHT":
		return walk(0, 1)
	}
	place := func(name string) (int, int) {
		x, i := 0, 0
		for ; i < len(name) && name[i]|0x20 >= 'a' && name[i]|0x20 <= 'z'; i++ {
			x = x*26 + int(name[i]|0x20-'a') + 1
		}
		y, _ := strconv.Atoi(name[i:])
		return y - 1, x - 1
	}
	y1, x1 := place(from)
	y2, x2 := y1, x1
	if to != "" {
		y2, x2 = place(to)
	}
	y1, y2, x1, x2 = min(y1, y2), max(y1, y2), min(x1, x2), max(x1, x2)
	if y1 < 0 || x1 < 0 {
		return nil, false
	}
	for y := y1; y <= y2 && y < len(rows); y++ {
		for x := x1; x <= x2 && x < len(rows[y]); x++ {
			if v, ok := cellNumber(text(rows[y][x])); ok {
				out = append(out, v)
			}
		}
	}
	// One cell that is not there, or holds no number, is 0.
	if to == "" && len(out) == 0 {
		if y1 >= len(rows) || x1 >= len(rows[y1]) {
			return nil, false
		}
		return []float64{0}, true
	}
	return out, true
}
