package document

import (
	"context"
	"recursiveai.org/go/onedocument/internal/stop"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/textops"
)

// SearchOption configures [Document.Find] and [Document.Replace].
type SearchOption interface{ applySearch(*searchConfig) }

type searchConfig struct {
	kinds      map[StoryKind]bool // nil for every story
	fieldCodes bool
	author     string
	tracked    bool
	track      []TrackOption
	format     *RunProperties
}

type searchOption func(*searchConfig)

func (f searchOption) applySearch(c *searchConfig) { f(c) }

// SearchStories limits a search to stories of the given kinds; the default is
// every story: body, headers, footers, footnotes, endnotes, comments and text
// boxes.
func SearchStories(kinds ...StoryKind) SearchOption {
	return searchOption(func(c *searchConfig) {
		c.kinds = map[StoryKind]bool{}
		for _, k := range kinds {
			c.kinds[k] = true
		}
	})
}

// SearchFieldCodes searches field instructions too, each piece of an
// instruction on its own.
func SearchFieldCodes() SearchOption {
	return searchOption(func(c *searchConfig) { c.fieldCodes = true })
}

// ReplaceTracked records each replacement as a tracked deletion and insertion
// by author. It has no effect on [Document.Find].
func ReplaceTracked(author string, options ...TrackOption) SearchOption {
	return searchOption(func(c *searchConfig) { c.author, c.tracked, c.track = author, true, options })
}

// ReplaceFormat gives every replacement the properties set in props, over the
// formatting of the text it replaces. A tracked replacement needs no record of
// it: it is part of the insertion. It has no effect on [Document.Find] or on
// replacements in field codes.
func ReplaceFormat(props RunProperties) SearchOption {
	return searchOption(func(c *searchConfig) { c.format = &props })
}

// formatRange applies props to the runs of n characters from offset.
func formatRange(p Paragraph, offset, n int, props RunProperties) error {
	if n == 0 {
		return nil
	}
	list, err := cutOut(p, offset, n)
	if err != nil {
		return err
	}
	for _, u := range list {
		if !u.math && !movedAway(u.node, p.node) {
			if err := (Run{p, u.node}).SetFormat(props); err != nil {
				return err
			}
		}
	}
	return nil
}

// searchText is the current text of a paragraph, and for each of its runes the
// character offset that [Tracker] and the run editing use.
type searchText struct {
	text    string
	offsets []int
}

// movedAway reports a run that stands under a deletion or the source of a move.
func movedAway(n, stop markup.Node) bool {
	for a := n.Parent(); !a.IsZero() && a != stop; a = a.Parent() {
		if isW(a, "del") || isW(a, "moveFrom") {
			return true
		}
	}
	return false
}

func searchable(p Paragraph) searchText {
	var b strings.Builder
	var offsets []int
	var codes []bool // for every open field, whether its instruction is being read
	inCode := func() bool {
		for _, c := range codes {
			if c {
				return true
			}
		}
		return false
	}
	at := 0
	p.walkInline(func(r Run, math markup.Node) bool {
		if !math.IsZero() {
			at++
			return true
		}
		gone := movedAway(r.node, p.node)
		for it := range r.Items() {
			switch it.Kind {
			case FieldBeginItem:
				codes = append(codes, true)
			case FieldSeparateItem:
				if n := len(codes); n > 0 {
					codes[n-1] = false
				}
			case FieldEndItem:
				if n := len(codes); n > 0 {
					codes = codes[:n-1]
				}
			}
			var s string
			switch it.Kind {
			case TextItem:
				s = it.Text
			case TabItem, PositionalTabItem:
				s = "\t"
			case LineBreakItem, PageBreakItem, ColumnBreakItem:
				s = "\n"
			case NoBreakHyphenItem:
				s = "\u2011"
			}
			if s != "" && !gone && !inCode() {
				i := at
				for _, c := range s {
					b.WriteRune(c)
					offsets = append(offsets, i)
					i++
				}
			}
			at += it.Len()
		}
		return true
	})
	return searchText{b.String(), offsets}
}

// searched lists the paragraphs a search goes through.
func (d *Document) searched(c *searchConfig) ([]Paragraph, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var out []Paragraph
	seen := map[markup.Node]bool{}
	for _, s := range stories {
		if c.kinds != nil && !c.kinds[s.kind] {
			continue
		}
		for p := range s.Paragraphs() {
			if !seen[p.node] {
				seen[p.node] = true
				out = append(out, p)
			}
		}
	}
	return out, nil
}

// instructions lists the elements and attributes that hold field instructions.
func (d *Document) instructions(c *searchConfig) ([]markup.Node, []string, error) {
	paragraphs, err := d.searched(c)
	if err != nil {
		return nil, nil, err
	}
	var nodes []markup.Node
	var parts []string
	for _, p := range paragraphs {
		for n := range p.node.Descendants() {
			if (isW(n, "instrText") || isW(n, "fldSimple")) && inParagraph(n, p.node) && !movedAway(n, p.node) {
				nodes, parts = append(nodes, n), append(parts, p.part.Name())
			}
		}
	}
	return nodes, parts, nil
}

func instruction(n markup.Node) string {
	if isW(n, "fldSimple") {
		return attrS(n, "instr")
	}
	return n.Text()
}

// Hit is a match found in a document. From and To are the positions before its
// first character and after its last, as [Document.AddBookmark],
// [Document.AddComment] and the editing of a [Tracker] take them; both are the
// zero Position for a match in a field code.
type Hit struct {
	textops.Hit
	From, To Position
}

// Find returns the matches of q in the current text, in document order. A match
// may cross runs, links and fields' results, never paragraphs. Deleted text is
// not searched.
func (d *Document) Find(q textops.Query, opts ...SearchOption) ([]Hit, error) {
	m, err := q.Compile()
	if err != nil {
		return nil, err
	}
	var c searchConfig
	for _, o := range opts {
		o.applySearch(&c)
	}
	paragraphs, err := d.searched(&c)
	if err != nil {
		return nil, err
	}
	var out []Hit
	for _, p := range paragraphs {
		t := searchable(p)
		for _, found := range m.Find(t.text) {
			first := utf8.RuneCountInString(t.text[:found.Start])
			last := first + utf8.RuneCountInString(t.text[found.Start:found.End])
			out = append(out, Hit{textops.Hit{Text: t.text[found.Start:found.End], Part: p.part.Name()},
				Position{p, t.offsets[first]}, Position{p, t.offsets[last-1] + 1}})
		}
	}
	if c.fieldCodes {
		nodes, parts, err := d.instructions(&c)
		if err != nil {
			return nil, err
		}
		for i, n := range nodes {
			s := instruction(n)
			for _, found := range m.Find(s) {
				out = append(out, Hit{Hit: textops.Hit{Text: s[found.Start:found.End], Part: parts[i], Where: "field code"}})
			}
		}
	}
	return out, nil
}

// Replace replaces the matches of q with with. The new text takes the
// formatting of the first character it replaces; bookmarks, fields, links,
// drawings and unknown markup stay where they are. Matches that cannot be
// edited safely are listed in the report and left alone.
func (d *Document) Replace(q textops.Query, with string, opts ...SearchOption) (textops.Report, error) {
	return d.ReplaceContext(context.Background(), q, with, opts...)
}

// ReplaceContext is [Document.Replace], abandoned with the error of ctx when
// ctx is done. The paragraphs and field codes dealt with by then stay
// replaced, each of them completely, and the report lists them; the others
// are as they were.
func (d *Document) ReplaceContext(ctx context.Context, q textops.Query, with string, opts ...SearchOption) (textops.Report, error) {
	var report textops.Report
	check := stop.New(ctx)
	if err := check.Err(); err != nil {
		return report, err
	}
	m, err := q.Compile()
	if err != nil {
		return report, err
	}
	if err := m.CheckReplacement(with); err != nil {
		return report, err
	}
	var c searchConfig
	for _, o := range opts {
		o.applySearch(&c)
	}
	paragraphs, err := d.searched(&c)
	if err != nil {
		return report, err
	}
	var tracker *Tracker
	if c.tracked {
		if tracker, err = d.Track(c.author, c.track...); err != nil {
			return report, err
		}
	}
	for _, p := range paragraphs {
		if err := check.Step(); err != nil {
			return report, err
		}
		t := searchable(p)
		matches := m.Find(t.text)
		if len(matches) == 0 {
			continue
		}
		items := make([]textops.Replacement, len(matches))
		failed := make([]bool, len(matches))
		// From the end, so that the offsets before a change still hold.
		for i := len(matches) - 1; i >= 0; i-- {
			found := matches[i]
			first := utf8.RuneCountInString(t.text[:found.Start])
			last := first + utf8.RuneCountInString(t.text[found.Start:found.End])
			from, to := t.offsets[first], t.offsets[last-1]+1
			repl := m.Replacement(t.text, found, with)
			items[i] = textops.Replacement{Hit: textops.Hit{Text: t.text[found.Start:found.End], Part: p.part.Name()}, New: repl, Tracked: c.tracked}
			if tracker != nil {
				err = tracker.ReplaceText(p, from, to-from, repl)
			} else {
				err = replaceRuns(p, from, to-from, repl)
			}
			if err == nil && c.format != nil {
				err = formatRange(p, from, utf8.RuneCountInString(repl), *c.format)
			}
			if err != nil {
				failed[i] = true
			}
		}
		for i := range items {
			if failed[i] {
				report.Issues = append(report.Issues, textops.Issue{Hit: items[i].Hit, Code: textops.IssueMarkup})
			} else {
				report.Items = append(report.Items, items[i])
			}
		}
	}
	if c.fieldCodes {
		nodes, parts, err := d.instructions(&c)
		if err != nil {
			return report, err
		}
		for i, n := range nodes {
			if err := check.Step(); err != nil {
				return report, err
			}
			s := instruction(n)
			matches := m.Find(s)
			if len(matches) == 0 {
				continue
			}
			var b strings.Builder
			var items []textops.Replacement
			end := 0
			for _, found := range matches {
				repl := m.Replacement(s, found, with)
				b.WriteString(s[end:found.Start] + repl)
				end = found.End
				items = append(items, textops.Replacement{Hit: textops.Hit{Text: s[found.Start:found.End], Part: parts[i], Where: "field code"}, New: repl})
			}
			b.WriteString(s[end:])
			switch {
			case c.tracked:
				err = errUntracked
			case isW(n, "fldSimple"):
				err = setW(n, "instr", b.String())
			default:
				err = n.SetText(b.String())
			}
			if err != nil {
				for _, it := range items {
					report.Issues = append(report.Issues, textops.Issue{Hit: it.Hit, Code: textops.IssueMarkup})
				}
				continue
			}
			report.Items = append(report.Items, items...)
		}
	}
	return report, check.Err()
}

var errUntracked = invalid("docx.untracked", "a field instruction cannot be changed as a tracked change")

// textual reports an item that is part of a paragraph's text, as opposed to a
// field mark, a drawing or a reference that stays when the text around it goes.
func textual(it Item) bool {
	switch it.Kind {
	case TextItem, TabItem, PositionalTabItem, LineBreakItem, PageBreakItem, ColumnBreakItem, NoBreakHyphenItem, SoftHyphenItem, SymbolItem:
		return true
	}
	return false
}

// replaceRuns replaces length characters at offset with text in one run, which
// takes the formatting of the first run that loses text.
func replaceRuns(p Paragraph, offset, length int, text string) error {
	list, err := cutOut(p, offset, length)
	if err != nil {
		return err
	}
	var runs []Run
	for _, u := range list {
		if u.math {
			return invalid("docx.offset", "the text holds an equation")
		}
		if u.length > 0 && !movedAway(u.node, p.node) {
			runs = append(runs, Run{p, u.node})
		}
	}
	if len(runs) == 0 {
		return invalid("docx.offset", "there is no text there")
	}
	first := runs[0]
	rPr := ""
	if x := first.rPr(); !x.IsZero() {
		rPr = string(x.XML())
	}
	if text != "" {
		w := writer(p.node)
		if _, err := first.node.InsertXMLBefore(w.el("r", rPr+w.runContent(text, "t"))); err != nil {
			return err
		}
	}
	for _, r := range runs {
		var gone []markup.Node
		kept := false
		for it := range r.Items() {
			if textual(it) {
				gone = append(gone, it.node)
			} else {
				kept = true
			}
		}
		for _, n := range gone {
			if err := n.Remove(); err != nil {
				return err
			}
		}
		if !kept {
			if err := r.node.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

// inParagraph reports that n is not in a paragraph of its own inside p, as the
// content of a text box is.
func inParagraph(n, p markup.Node) bool {
	for a := n.Parent(); !a.IsZero() && a != p; a = a.Parent() {
		if isW(a, "p") {
			return false
		}
	}
	return true
}
