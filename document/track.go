package document

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
)

// Tracker edits a document and records each edit as a tracked change of one
// author (ECMA-376 Part 1, 17.13.5).
//
// Offsets are those of [Position]: they count the characters of the paragraph as
// it reads with every change accepted. An edit that Word would not record is not
// recorded: what an author takes back out of their own insertion is just
// removed, and formatting it leaves no record.
type Tracker struct {
	d      *Document
	author string
	date   string
	next   int
}

// TrackOption configures [Document.Track].
type TrackOption interface{ applyTrack(*trackConfig) }

type trackConfig struct {
	date    time.Time
	firstID int
}

type trackOption func(*trackConfig)

func (o trackOption) applyTrack(c *trackConfig) { o(c) }

// TrackDate dates the changes. Without it they carry no date: the clock is not
// read.
func TrackDate(t time.Time) TrackOption { return trackOption(func(c *trackConfig) { c.date = t }) }

// TrackFirstID numbers the changes from id on. Without it they follow the
// largest w:id in the document.
func TrackFirstID(id int) TrackOption { return trackOption(func(c *trackConfig) { c.firstID = id }) }

// Track returns a [Tracker] that records edits as the author's. It fails with
// [diag.ErrInvalid] without an author, or if the id given by [TrackFirstID] is
// in use.
func (d *Document) Track(author string, options ...TrackOption) (*Tracker, error) {
	var c trackConfig
	for _, o := range options {
		o.applyTrack(&c)
	}
	if author == "" {
		return nil, invalid("docx.track", "a tracked change needs an author")
	}
	_, roots, err := d.revisionParts()
	if err != nil {
		return nil, err
	}
	largest, taken := 0, false
	for _, root := range roots {
		for n := range root.Descendants() {
			if n.Kind() != markup.ElementNode {
				continue
			}
			if id, ok := intAttr(n, "id"); ok && n.NamespaceURI() != "" && wName(n) != "" {
				largest = max(largest, id)
				taken = taken || c.firstID != 0 && id == c.firstID
			}
		}
	}
	t := &Tracker{d: d, author: author, next: largest + 1}
	if c.firstID != 0 {
		if taken {
			return nil, invalid("docx.track-id", "the id "+itoa(c.firstID)+" is in use")
		}
		t.next = c.firstID
	}
	if !c.date.IsZero() {
		t.date = c.date.UTC().Format("2006-01-02T15:04:05Z")
	}
	return t, nil
}

// stamp returns the attributes of a new change, with the extra ones.
func (t *Tracker) stamp(extra ...string) []string {
	a := []string{"id", itoa(t.next), "author", t.author}
	t.next++
	if t.date != "" {
		a = append(a, "date", t.date)
	}
	return append(a, extra...)
}

// moveStamp is [Tracker.stamp] for the start of a move range, whose date the
// schema requires (CT_MoveBookmark): changes without one are given the first
// day of 1900, so that the clock stays unread.
func (t *Tracker) moveStamp(name string) []string {
	a := t.stamp("name", name)
	if t.date == "" {
		a = append(a, "date", "1900-01-01T00:00:00Z")
	}
	return a
}

// own reports whether n stands inside an insertion of the tracker's author.
func (t *Tracker) own(n markup.Node) bool {
	for ; n.Kind() == markup.ElementNode && !isW(n, "p"); n = n.Parent() {
		if (isW(n, "ins") || isW(n, "moveTo")) && attrS(n, "author") == t.author {
			return true
		}
	}
	return false
}

// startTag returns the start tag of an element, opened even if it was closed in
// itself.
func startTag(n markup.Node) string {
	x := n.XML()
	var quote byte
	for i, c := range x {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return strings.TrimSuffix(string(x[:i]), "/") + ">"
		}
	}
	return string(x)
}

// splitAfter makes c the last child of its parent, moving what follows it to a
// second element like the parent. It returns that element, or the zero Node if
// nothing followed.
func splitAfter(c markup.Node) (markup.Node, error) {
	parent := c.Parent()
	var rest []markup.Node
	for n := c.NextElement(); !n.IsZero(); n = n.NextElement() {
		rest = append(rest, n)
	}
	if len(rest) == 0 {
		return markup.Node{}, nil
	}
	second, err := parent.InsertXMLAfter(startTag(parent) + "</" + parent.QName() + ">")
	if err != nil {
		return second, err
	}
	for _, n := range rest {
		if err := second.AppendChild(n); err != nil {
			return second, err
		}
	}
	return second, nil
}

// unit is a run or an equation of a paragraph, with where it stands.
type unit struct {
	node          markup.Node
	math          bool
	start, length int
}

func units(p Paragraph) []unit {
	var out []unit
	at := 0
	p.walkInline(func(r Run, math markup.Node) bool {
		u := unit{node: r.node, start: at}
		if !math.IsZero() {
			u.node, u.math, u.length = math, true, 1
		} else {
			for it := range r.Items() {
				u.length += it.Len()
			}
		}
		at += u.length
		out = append(out, u)
		return true
	})
	return out
}

// splitAt divides the run that holds offset, so that one ends there.
func splitAt(p Paragraph, offset int) error {
	if offset < 0 {
		return invalid("docx.offset", "a negative offset")
	}
	end := 0
	for _, u := range units(p) {
		end = u.start + u.length
		if offset > u.start && offset < end {
			if u.math {
				return invalid("docx.offset", "the offset is inside an equation")
			}
			return splitRun(Run{p, u.node}, offset-u.start)
		}
	}
	if offset > end {
		return invalid("docx.offset", "the offset "+itoa(offset)+" is past the end of the paragraph")
	}
	return nil
}

// splitRun divides a run after at characters.
func splitRun(r Run, at int) error {
	var move []markup.Node
	var tail string
	n := 0
	for it := range r.Items() {
		switch l := it.Len(); {
		case n >= at && (l > 0 || n > at):
			move = append(move, it.node)
		case n+l > at:
			if it.Kind != TextItem || !isW(it.node, "t") {
				return invalid("docx.offset", "the offset is inside something that cannot be divided")
			}
			cut := 0
			for range at - n {
				_, size := utf8.DecodeRuneInString(it.Text[cut:])
				cut += size
			}
			t := writer(r.node)
			tail = t.runContent(it.Text[cut:], "t")
			if _, err := it.node.ReplaceXML(t.runContent(it.Text[:cut], "t")); err != nil {
				return err
			}
			n += l
			continue
		}
		n += it.Len()
	}
	rPr := ""
	if x := r.rPr(); !x.IsZero() {
		rPr = string(x.XML())
	}
	second, err := r.node.InsertXMLAfter(startTag(r.node) + rPr + tail + "</" + r.node.QName() + ">")
	if err != nil {
		return err
	}
	for _, c := range move {
		if err := second.AppendChild(c); err != nil {
			return err
		}
	}
	return nil
}

// cutOut divides the runs at both ends of a range and returns what lies in it.
func cutOut(p Paragraph, offset, length int) ([]unit, error) {
	if length < 0 {
		return nil, invalid("docx.offset", "a negative length")
	}
	if err := splitAt(p, offset); err != nil {
		return nil, err
	}
	if err := splitAt(p, offset+length); err != nil {
		return nil, err
	}
	var out []unit
	for _, u := range units(p) {
		inside := u.start >= offset && u.start+u.length <= offset+length
		if inside && (u.length > 0 || u.start > offset && u.start < offset+length) {
			out = append(out, u)
		}
	}
	return out, nil
}

// wrap puts each stretch of neighbouring nodes into a new element of the name,
// and returns the elements.
func (t *Tracker) wrap(name string, nodes []markup.Node) ([]markup.Node, error) {
	var out []markup.Node
	for i := 0; i < len(nodes); {
		j := i + 1
		for j < len(nodes) && nodes[j-1].NextElement() == nodes[j] {
			j++
		}
		w, err := nodes[i].InsertXMLBefore(writer(nodes[i]).el(name, "", t.stamp()...))
		if err != nil {
			return out, err
		}
		for _, n := range nodes[i:j] {
			if err := w.AppendChild(n); err != nil {
				return out, err
			}
		}
		out = append(out, w)
		i = j
	}
	return out, nil
}

// asDeleted turns the text of a run into deleted text.
func asDeleted(run markup.Node) error {
	var found []markup.Node
	for c := range run.Elements() {
		if isW(c, "t") || isW(c, "instrText") {
			found = append(found, c)
		}
	}
	for _, c := range found {
		local := "delText"
		if c.LocalName() == "instrText" {
			local = "delInstrText"
		}
		if err := rename(c, local); err != nil {
			return err
		}
	}
	return nil
}

// remove takes runs out of the accepted text: those of the author's own
// insertions for good, the others tracked under name, "del" or "moveFrom". It
// returns the new elements.
func (t *Tracker) remove(name string, list []unit) ([]markup.Node, error) {
	var tracked []markup.Node
	for _, u := range list {
		if !t.own(u.node) {
			tracked = append(tracked, u.node)
			continue
		}
		parent := u.node.Parent()
		if err := u.node.Remove(); err != nil {
			return nil, err
		}
		if (isW(parent, "ins") || isW(parent, "moveTo")) && parent.FirstElement().IsZero() {
			if err := parent.Remove(); err != nil {
				return nil, err
			}
		}
	}
	if name == "del" {
		for _, n := range tracked {
			if isW(n, "r") {
				if err := asDeleted(n); err != nil {
					return nil, err
				}
			}
		}
	}
	return t.wrap(name, tracked)
}

// typingFormat returns the run properties new text takes from a run.
func typingFormat(run markup.Node) string {
	rPr := child(run, "rPr")
	if rPr.IsZero() {
		return ""
	}
	inner := xmlWithout(rPr, "ins", "del", "moveFrom", "moveTo", "rPrChange")
	if inner == "" {
		return ""
	}
	return writer(run).el("rPr", inner)
}

// formatAt returns the run properties of the text before offset, or else of the
// text after it.
func formatAt(p Paragraph, offset int) string {
	var chosen markup.Node
	for _, u := range units(p) {
		if u.math || u.length == 0 || !(Run{p, u.node}).hasText() {
			continue
		}
		if u.start < offset || chosen.IsZero() {
			chosen = u.node
		}
		if u.start+u.length >= offset {
			break
		}
	}
	return typingFormat(chosen)
}

func (r Run) hasText() bool {
	for it := range r.Items() {
		if it.Kind == TextItem {
			return true
		}
	}
	return false
}

// insert puts content at offset inside a new element of the name, "ins" or
// "moveTo", and returns that element. In the author's own insertion no new
// element is needed, and the returned node is zero.
func (t *Tracker) insert(p Paragraph, offset int, name, content string) (markup.Node, error) {
	if err := splitAt(p, offset); err != nil {
		return markup.Node{}, err
	}
	var prev, next markup.Node
	for _, u := range units(p) {
		if u.start+u.length <= offset {
			prev = u.node
		} else {
			next = u.node
			break
		}
	}
	w := writer(p.node)
	// Deletions stand before what is typed in their place.
	anchor := prev
	if anchor.IsZero() && next.IsZero() {
		for c := range p.node.Elements() {
			if !isW(c, "pPr") {
				anchor = c
			}
		}
	}
	for !anchor.IsZero() {
		n := anchor.NextElement()
		if !isW(n, "del") && !isW(n, "moveFrom") {
			break
		}
		anchor = n
	}
	if !anchor.IsZero() {
		if name == "ins" && t.own(anchor) {
			_, err := anchor.InsertXMLAfter(content)
			return markup.Node{}, err
		}
		// Changes do not nest in insertions: they are divided instead.
		for up := anchor.Parent(); changeOf(up) != Unchanged; up = anchor.Parent() {
			if _, err := splitAfter(anchor); err != nil {
				return markup.Node{}, err
			}
			anchor = up
		}
		return anchor.InsertXMLAfter(w.el(name, content, t.stamp()...))
	}
	if !next.IsZero() {
		for changeOf(next.Parent()) != Unchanged {
			next = next.Parent()
		}
		return next.InsertXMLBefore(w.el(name, content, t.stamp()...))
	}
	return p.node.AppendXML(w.el(name, content, t.stamp()...))
}

// InsertText inserts text at offset, in the formatting of the text before it.
// Tabs, line feeds and form feeds become tabs, line breaks and page breaks.
func (t *Tracker) InsertText(p Paragraph, offset int, text string) error {
	if text == "" {
		return nil
	}
	if err := splitAt(p, offset); err != nil {
		return err
	}
	w := writer(p.node)
	_, err := t.insert(p, offset, "ins", w.el("r", formatAt(p, offset)+w.runContent(text, "t")))
	return err
}

// DeleteText deletes length characters from offset.
func (t *Tracker) DeleteText(p Paragraph, offset, length int) error {
	list, err := cutOut(p, offset, length)
	if err != nil {
		return err
	}
	_, err = t.remove("del", list)
	return err
}

// ReplaceText deletes length characters from offset and inserts text there, in
// the formatting of the first character deleted.
func (t *Tracker) ReplaceText(p Paragraph, offset, length int, text string) error {
	list, err := cutOut(p, offset, length)
	if err != nil {
		return err
	}
	format := formatAt(p, offset)
	for _, u := range list {
		if !u.math && u.length > 0 {
			format = typingFormat(u.node)
			break
		}
	}
	if _, err := t.remove("del", list); err != nil {
		return err
	}
	if text == "" {
		return nil
	}
	w := writer(p.node)
	_, err = t.insert(p, offset, "ins", w.el("r", format+w.runContent(text, "t")))
	return err
}

// copyOf returns the XML of the runs and equations.
func copyOf(list []unit) string {
	var b strings.Builder
	for _, u := range list {
		b.Write(u.node.XML())
	}
	return b.String()
}

// moveRange puts range markers of the family, "moveFrom" or "moveTo", with the
// name around the elements from first to last.
func (t *Tracker) moveRange(family, name string, first, last markup.Node) error {
	w := writer(first)
	start := t.moveStamp(name)
	if _, err := first.InsertXMLBefore(w.el(family+"RangeStart", "", start...)); err != nil {
		return err
	}
	_, err := last.InsertXMLAfter(w.el(family+"RangeEnd", "", "id", start[1]))
	return err
}

// MoveOption configures [Tracker.MoveText] and [Tracker.MoveParagraph].
type MoveOption interface{ applyMove(*moveConfig) }

type moveConfig struct{ name string }

type moveOption func(*moveConfig)

func (o moveOption) applyMove(c *moveConfig) { o(c) }

// WithMoveName names a move, the name that ties where the content went from to
// where it went (ECMA-376 Part 1, 17.13.5.23). Without it the moves are named
// "move" and a number. A name already in use is refused.
func WithMoveName(name string) MoveOption {
	return moveOption(func(c *moveConfig) { c.name = name })
}

// moveName is the name of the next move.
func (t *Tracker) moveName(options []MoveOption) (string, error) {
	var c moveConfig
	for _, o := range options {
		o.applyMove(&c)
	}
	if c.name == "" {
		return "move" + itoa(t.next), nil
	}
	_, roots, err := t.d.revisionParts()
	if err != nil {
		return "", err
	}
	for _, root := range roots {
		for n := range root.Descendants() {
			if (isW(n, "moveFromRangeStart") || isW(n, "moveToRangeStart")) && attrS(n, "name") == c.name {
				return "", invalid("docx.move", "there is a move of that name")
			}
		}
	}
	return c.name, nil
}

// MoveText moves length characters from offset to toOffset of another place,
// which may be in the same paragraph but not inside what is moved. Offsets are
// those before the move.
func (t *Tracker) MoveText(from Paragraph, offset, length int, to Paragraph, toOffset int, options ...MoveOption) error {
	if from == to && toOffset > offset && toOffset < offset+length {
		return invalid("docx.move", "text cannot move into itself")
	}
	name, err := t.moveName(options)
	if err != nil {
		return err
	}
	list, err := cutOut(from, offset, length)
	if err != nil || len(list) == 0 {
		return err
	}
	if err := splitAt(to, toOffset); err != nil {
		return err
	}
	added, err := t.insert(to, toOffset, "moveTo", copyOf(list))
	if err != nil {
		return err
	}
	if !added.IsZero() {
		if err := t.moveRange("moveTo", name, added, added); err != nil {
			return err
		}
	}
	// Without a destination of its own the source is a plain deletion.
	if added.IsZero() {
		_, err = t.remove("del", list)
		return err
	}
	removed, err := t.remove("moveFrom", list)
	if err != nil || len(removed) == 0 {
		return err
	}
	return t.moveRange("moveFrom", name, removed[0], removed[len(removed)-1])
}

// markAs records the paragraph mark as inserted, deleted or moved.
func (t *Tracker) markAs(p markup.Node, name string) error {
	pPr, err := ensureFirst(p, "pPr")
	if err != nil {
		return err
	}
	rPr, err := ensure(pPr, pPrOrder, "rPr")
	if err != nil {
		return err
	}
	_, err = insertOrdered(rPr, rPrOrder, name, writer(p).el(name, "", t.stamp()...))
	return err
}

// copiedProperties returns the paragraph properties a copy of p starts with.
func copiedProperties(p Paragraph) string {
	pPr := p.pPr()
	if pPr.IsZero() {
		return ""
	}
	w := writer(p.node)
	inner := xmlWithout(pPr, "rPr", "sectPr", "pPrChange") + typingFormat(pPr)
	if inner == "" {
		return ""
	}
	return w.el("pPr", inner)
}

// InsertParagraph inserts a paragraph holding text after another, with its
// properties.
func (t *Tracker) InsertParagraph(after Paragraph, text string) (Paragraph, error) {
	w := writer(after.node)
	content := ""
	if text != "" {
		content = w.el("ins", w.el("r", formatAt(after, after.Len())+w.runContent(text, "t")), t.stamp()...)
	}
	n, err := after.node.InsertXMLAfter(w.el("p", copiedProperties(after)+content))
	if err != nil {
		return Paragraph{}, err
	}
	return Paragraph{t.d, after.part, n}, t.markAs(n, "ins")
}

// DeleteParagraph deletes a paragraph, its content and its mark.
func (t *Tracker) DeleteParagraph(p Paragraph) error {
	ownMark := false
	for c := range kids(child(p.pPr(), "rPr")) {
		ownMark = ownMark || isW(c, "ins") && attrS(c, "author") == t.author
	}
	if _, err := t.remove("del", units(p)); err != nil {
		return err
	}
	if !ownMark {
		return t.markAs(p.node, "del")
	}
	for c := range p.node.Elements() {
		if !isW(c, "pPr") && !isMarker(c) {
			return nil
		}
	}
	return p.Remove()
}

// MoveParagraph moves a paragraph to follow another.
func (t *Tracker) MoveParagraph(p, after Paragraph, options ...MoveOption) error {
	if p == after {
		return invalid("docx.move", "a paragraph cannot follow itself")
	}
	if !child(p.pPr(), "sectPr").IsZero() {
		return invalid("docx.move", "a paragraph that ends a section cannot move")
	}
	w := writer(p.node)
	list := units(p)
	name, err := t.moveName(options)
	if err != nil {
		return err
	}

	n, err := after.node.InsertXMLAfter(w.el("p", copiedProperties(p)))
	if err != nil {
		return err
	}
	if err := t.markAs(n, "moveTo"); err != nil {
		return err
	}
	if len(list) > 0 {
		if _, err := n.AppendXML(w.el("moveTo", copyOf(list), t.stamp()...)); err != nil {
			return err
		}
	}
	// The ranges open inside their paragraph and close after it, so that they
	// cover its mark.
	mark := func(p markup.Node, family string) error {
		start := t.moveStamp(name)
		if _, err := p.FirstElement().InsertXMLAfter(w.el(family+"RangeStart", "", start...)); err != nil {
			return err
		}
		_, err := p.InsertXMLAfter(w.el(family+"RangeEnd", "", "id", start[1]))
		return err
	}
	if err := mark(n, "moveTo"); err != nil {
		return err
	}
	if _, err := t.remove("moveFrom", list); err != nil {
		return err
	}
	if err := t.markAs(p.node, "moveFrom"); err != nil {
		return err
	}
	return mark(p.node, "moveFrom")
}

// record runs edit on the properties that get returns and keeps what they were
// in a change element, unless one is there already: the first record is the
// state before tracking. The names in skip are not part of the record.
func (t *Tracker) record(get func() markup.Node, change, inner string, edit func() error, skip ...string) error {
	old := ""
	if props := get(); !props.IsZero() {
		old = xmlWithout(props, append(skip, change)...)
	}
	if err := edit(); err != nil {
		return err
	}
	props := get()
	if props.IsZero() || !props.Child(nsW, change).IsZero() {
		return nil
	}
	w := writer(props)
	a := t.stamp()
	_, err := props.AppendXML(w.el(change, w.el(inner, old), a...))
	return err
}

// FormatText applies every property that is set in props to length characters
// from offset.
func (t *Tracker) FormatText(p Paragraph, offset, length int, props RunProperties) error {
	return t.FormatTextFunc(p, offset, length, func(r Run) error { return r.SetFormat(props) })
}

// FormatTextFunc records what edit does to the properties of the runs that
// hold length characters from offset. edit is called once for each run, to
// change its properties and nothing else, through [Run.SetFormat] or
// [Run.Node].
func (t *Tracker) FormatTextFunc(p Paragraph, offset, length int, edit func(Run) error) error {
	list, err := cutOut(p, offset, length)
	if err != nil {
		return err
	}
	for _, u := range list {
		if u.math {
			continue
		}
		r := Run{p, u.node}
		if t.own(u.node) {
			err = edit(r)
		} else {
			err = t.record(r.rPr, "rPrChange", "rPr", func() error { return edit(r) }, "ins", "del", "moveFrom", "moveTo")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// FormatParagraph applies every property that is set in props to the paragraph.
func (t *Tracker) FormatParagraph(p Paragraph, props ParagraphProperties) error {
	return t.FormatParagraphFunc(p, func() error { return p.SetFormat(props) })
}

// FormatParagraphFunc records what edit does to the properties of the
// paragraph.
func (t *Tracker) FormatParagraphFunc(p Paragraph, edit func() error) error {
	return t.record(p.pPr, "pPrChange", "pPr", edit, "rPr", "sectPr")
}

// FormatSection records what edit, which changes the section's properties
// through its methods, does to them.
func (t *Tracker) FormatSection(s *Section, edit func() error) error {
	if _, err := s.ensureSect(); err != nil {
		return err
	}
	return t.record(func() markup.Node { return s.sect }, "sectPrChange", "sectPr", edit, "headerReference", "footerReference")
}

// FormatTable applies every property that is set in props to the table.
func (t *Tracker) FormatTable(tbl Table, props TableProperties) error {
	return t.FormatTableFunc(tbl, func() error { return tbl.SetFormat(props) })
}

// FormatTableFunc records what edit does to the properties of the table.
func (t *Tracker) FormatTableFunc(tbl Table, edit func() error) error {
	return t.record(func() markup.Node { return child(tbl.node, "tblPr") }, "tblPrChange", "tblPr", edit)
}

// FormatRow applies every property that is set in props to the row.
func (t *Tracker) FormatRow(r Row, props RowProperties) error {
	return t.FormatRowFunc(r, func() error { return r.SetFormat(props) })
}

// FormatRowFunc records what edit does to the properties of the row.
func (t *Tracker) FormatRowFunc(r Row, edit func() error) error {
	return t.record(func() markup.Node { return child(r.node, "trPr") }, "trPrChange", "trPr", edit, "ins", "del")
}

// FormatCell applies every property that is set in props to the cell.
func (t *Tracker) FormatCell(c Cell, props CellProperties) error {
	return t.FormatCellFunc(c, func() error { return c.SetFormat(props) })
}

// FormatCellFunc records what edit does to the properties of the cell.
func (t *Tracker) FormatCellFunc(c Cell, edit func() error) error {
	return t.record(func() markup.Node { return child(c.node, "tcPr") }, "tcPrChange", "tcPr", edit,
		"cellIns", "cellDel", "cellMerge")
}

// ChangeTableGrid sets the widths of the columns of the table's grid and
// records the ones it had.
func (t *Tracker) ChangeTableGrid(tbl Table, widths []Twips) error {
	if len(widths) == 0 || slices.ContainsFunc(widths, func(w Twips) bool { return w < 0 }) {
		return invalid("docx.table", "a grid has columns, none of negative width")
	}
	grid := child(tbl.node, "tblGrid")
	if grid.IsZero() {
		return invalid("docx.table", "the table has no grid")
	}
	w := writer(grid)
	recorded := !grid.Child(nsW, "tblGridChange").IsZero()
	old := ""
	var columns []markup.Node
	for c := range kids(grid) {
		if isW(c, "gridCol") {
			columns = append(columns, c)
			old += string(c.XML())
		}
	}
	for _, c := range columns {
		if err := c.Remove(); err != nil {
			return err
		}
	}
	var cols strings.Builder
	for _, width := range widths {
		cols.WriteString(w.el("gridCol", "", "w", itoa(int(width))))
	}
	if _, err := grid.PrependXML(cols.String()); err != nil {
		return err
	}
	if recorded {
		return nil
	}
	// The change carries an id and nothing else (CT_TblGridChange).
	_, err := grid.AppendXML(w.el("tblGridChange", w.el("tblGrid", old), "id", itoa(t.next)))
	t.next++
	return err
}

// MarkRowInserted records a row that is there as inserted, so that rejecting
// the change removes it. A row already marked so is left alone. To record a row
// as deleted use [Tracker.DeleteRow].
func (t *Tracker) MarkRowInserted(r Row) error {
	if !child(child(r.node, "trPr"), "ins").IsZero() {
		return nil
	}
	return t.markRow(r.node, "ins")
}

// MarkCellInserted records a cell that is there as inserted. A cell already
// marked so is left alone. To record a cell as deleted use
// [Tracker.DeleteCell].
func (t *Tracker) MarkCellInserted(c Cell) error {
	if !child(child(c.node, "tcPr"), "cellIns").IsZero() {
		return nil
	}
	return t.cellMark(c, "cellIns")
}

// markRow records a row as inserted or deleted.
func (t *Tracker) markRow(row markup.Node, name string) error {
	trPr := child(row, "trPr")
	if trPr.IsZero() {
		var err error
		w := writer(row)
		if ex := row.Child(nsW, "tblPrEx"); !ex.IsZero() {
			trPr, err = ex.InsertXMLAfter(w.el("trPr", ""))
		} else {
			trPr, err = row.PrependXML(w.el("trPr", ""))
		}
		if err != nil {
			return err
		}
	}
	_, err := insertOrdered(trPr, trPrOrder, name, writer(row).el(name, "", t.stamp()...))
	return err
}

// insertedRow records the content of a new row, one run for each text.
func (t *Tracker) insertedRow(tbl Table, row markup.Node, texts []string) error {
	cells := cellNodes(row)
	if len(texts) > len(cells) {
		return invalid("docx.table", "more texts than the row has cells")
	}
	for i, n := range cells {
		p := n.Child(nsW, "p")
		if p.IsZero() {
			continue
		}
		if i < len(texts) && texts[i] != "" {
			w := writer(p)
			run := w.el("r", w.runContent(texts[i], "t"))
			if _, err := p.AppendXML(w.el("ins", run, t.stamp()...)); err != nil {
				return err
			}
		}
		if err := t.markAs(p, "ins"); err != nil {
			return err
		}
	}
	return t.markRow(row, "ins")
}

// InsertRow inserts a row at index, holding the texts, with the formatting
// [Table.InsertRow] gives it.
func (t *Tracker) InsertRow(tbl Table, index int, texts []string) error {
	if r, ok := tbl.Row(max(index-1, 0)); ok && len(texts) > len(cellNodes(r.node)) {
		return invalid("docx.table", "more texts than the row has cells")
	}
	if err := tbl.InsertRow(index); err != nil {
		return err
	}
	r, ok := tbl.Row(index)
	if !ok {
		return invalid("docx.table", "no such row")
	}
	return t.insertedRow(tbl, r.node, texts)
}

// DeleteRow deletes a row and its content. A row of the author's own insertion
// is just removed.
func (t *Tracker) DeleteRow(tbl Table, index int) error {
	r, ok := tbl.Row(index)
	if !ok {
		return invalid("docx.table", "no such row")
	}
	for c := range kids(child(r.node, "trPr")) {
		if isW(c, "ins") && attrS(c, "author") == t.author {
			return r.node.Remove()
		}
	}
	for _, c := range cellNodes(r.node) {
		for p := range tbl.cell(c).Paragraphs() {
			if err := t.DeleteParagraph(p); err != nil {
				return err
			}
		}
	}
	return t.markRow(r.node, "del")
}

// InsertTable inserts a table of the rows of texts after a paragraph, as
// [Story.InsertTable] does.
func (t *Tracker) InsertTable(after Paragraph, rows [][]string) (Table, error) {
	parent := after.node.Parent()
	holder := container{t.d, after.part, parent}
	at, i := -1, 0
	before := map[markup.Node]bool{}
	for b := range holder.Blocks() {
		before[b.Node()] = true
		if i++; b.Node() == after.node {
			at = i
		}
	}
	if at < 0 {
		return Table{}, invalid("docx.table", "the paragraph is not among the blocks of its container")
	}
	tbl, err := holder.InsertTable(at, rows)
	if err != nil {
		return tbl, err
	}
	// The paragraphs that keep it apart from its neighbours are new too.
	for b := range holder.Blocks() {
		if p, ok := b.(Paragraph); ok && !before[p.node] {
			if err := t.markAs(p.node, "ins"); err != nil {
				return tbl, err
			}
		}
	}
	for _, row := range tbl.rowNodes() {
		for _, c := range cellNodes(row) {
			p := c.Child(nsW, "p")
			var runs []markup.Node
			for r := range p.Elements() {
				if isW(r, "r") {
					runs = append(runs, r)
				}
			}
			if _, err := t.wrap("ins", runs); err != nil {
				return tbl, err
			}
			if err := t.markAs(p, "ins"); err != nil {
				return tbl, err
			}
		}
		if err := t.markRow(row, "ins"); err != nil {
			return tbl, err
		}
	}
	return tbl, nil
}

// DeleteTable deletes every row of the table.
func (t *Tracker) DeleteTable(tbl Table) error {
	for i := len(tbl.rowNodes()) - 1; i >= 0; i-- {
		if err := t.DeleteRow(tbl, i); err != nil {
			return err
		}
	}
	return nil
}

func (t *Tracker) cellMark(c Cell, name string, extra ...string) error {
	tcPr, err := ensureFirst(c.node, "tcPr")
	if err != nil {
		return err
	}
	_, err = insertOrdered(tcPr, tcPrOrder, name, writer(c.node).el(name, "", t.stamp(extra...)...))
	return err
}

// DeleteCell deletes one cell of a row.
func (t *Tracker) DeleteCell(c Cell) error {
	tcPr := child(c.node, "tcPr")
	if !child(tcPr, "cellDel").IsZero() {
		return nil
	}
	return t.cellMark(c, "cellDel")
}

// MergeUp merges a cell into the one above it. It fails with [diag.ErrInvalid]
// for a cell that is merged vertically already.
func (t *Tracker) MergeUp(c Cell) error {
	tcPr, err := ensureFirst(c.node, "tcPr")
	if err != nil {
		return err
	}
	if !child(tcPr, "vMerge").IsZero() || !child(tcPr, "cellMerge").IsZero() {
		return invalid("docx.merge", "the cell is merged vertically already")
	}
	if _, err := insertOrdered(tcPr, tcPrOrder, "vMerge", writer(c.node).el("vMerge", "")); err != nil {
		return err
	}
	return t.cellMark(c, "cellMerge", "vMerge", "cont")
}
