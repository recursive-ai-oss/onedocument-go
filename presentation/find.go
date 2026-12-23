package presentation

import (
	"context"
	"recursiveai.org/go/onedocument/internal/stop"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/textops"
)

// Part is a kind of slide-like part that a search goes through.
type Part uint8

// The parts that hold text.
const (
	SlidePart Part = iota
	NotesPart
	LayoutPart
	MasterPart
)

// searchedParagraph is one a:p with where it stands.
type searchedParagraph struct {
	node        markup.Node
	part, where string
	inTable     bool
	fallback    bool
}

// searched lists the paragraphs of the parts asked for: slides in order, each
// followed by its notes, then masters and their layouts, then the notes master
// (which belongs to MasterPart).
func (p *Presentation) searched(parts []Part) []searchedParagraph {
	var out []searchedParagraph
	add := func(s Surface, where string) {
		if s.Load() != nil {
			return // recorded as a defect
		}
		root := s.Node()
		skip := map[markup.Node]bool{}
		for n := range root.Descendants() {
			// Slide numbers are computed, not written text.
			if ph := n.Child(nsP, "nvSpPr").Child(nsP, "nvPr").Child(nsP, "ph"); n.Is(nsP, "sp") && (attr(ph, "type") == "sldNum" || attr(ph, "type") == "sldImg") {
				skip[n] = true
			}
			if !n.Is(nsA, "p") {
				continue
			}
			sp := searchedParagraph{node: n, part: s.Part().Name(), where: where}
			skipped := false
			for a := n.Parent(); !a.IsZero(); a = a.Parent() {
				sp.inTable = sp.inTable || a.Is(nsA, "tc")
				sp.fallback = sp.fallback || a.LocalName() == "Fallback"
				skipped = skipped || skip[a]
			}
			if !skipped {
				out = append(out, sp)
			}
		}
	}
	slides, notes := slices.Contains(parts, SlidePart), slices.Contains(parts, NotesPart)
	for _, s := range p.listSlides() {
		if slides {
			add(s, "slide")
		}
		if notes {
			if n := s.Notes(); n != nil {
				add(n, "notes")
			}
		}
	}
	for m := range p.Masters() {
		if slices.Contains(parts, MasterPart) {
			add(m, "master")
		}
		if slices.Contains(parts, LayoutPart) {
			for l := range m.Layouts() {
				add(l, "layout")
			}
		}
	}
	if slices.Contains(parts, MasterPart) {
		if n := p.NotesMaster(); n != nil {
			add(n, "notes master")
		}
	}
	return out
}

// segment is a run, field or break of a paragraph and its place in the text.
type segment struct {
	node        markup.Node
	start, size int
}

type paragraphRuns struct {
	text     string
	segments []segment
}

func paragraphText(p markup.Node) paragraphRuns {
	var b strings.Builder
	var out paragraphRuns
	for n := range p.Elements() {
		var s string
		switch {
		case n.Is(nsA, "r"), n.Is(nsA, "fld"):
			s = n.Child(nsA, "t").Text()
		case n.Is(nsA, "br"):
			s = "\n"
		default:
			continue
		}
		out.segments = append(out.segments, segment{n, b.Len(), len(s)})
		b.WriteString(s)
	}
	out.text = b.String()
	return out
}

// SearchOption configures [Presentation.Find] and [Presentation.Replace].
type SearchOption interface{ applySearch(*searchConfig) }

type searchConfig struct{ parts []Part }

type searchOption func(*searchConfig)

func (f searchOption) applySearch(c *searchConfig) { f(c) }

// SearchParts limits a search to the given parts of the presentation; the
// default, also when none are given, is slides and notes.
func SearchParts(parts ...Part) SearchOption {
	return searchOption(func(c *searchConfig) { c.parts = parts })
}

func searchedParts(opts []SearchOption) []Part {
	var c searchConfig
	for _, o := range opts {
		o.applySearch(&c)
	}
	if len(c.parts) == 0 {
		return []Part{SlidePart, NotesPart}
	}
	return c.parts
}

// Find returns the matches of q in the text of the given parts, slides and
// notes when none are given. A match may cross runs, never paragraphs. A line
// break reads as "\n". Charts, diagrams and comments are not searched.
func (p *Presentation) Find(q textops.Query, opts ...SearchOption) ([]textops.Hit, error) {
	m, err := q.Compile()
	if err != nil {
		return nil, err
	}
	parts := searchedParts(opts)
	var out []textops.Hit
	for _, sp := range p.searched(parts) {
		if sp.fallback {
			continue
		}
		t := paragraphText(sp.node)
		for _, found := range m.Find(t.text) {
			out = append(out, textops.Hit{Text: t.text[found.Start:found.End], Part: sp.part, Where: sp.where})
		}
	}
	return out, nil
}

// Replace replaces the matches of q with with in the slides and notes, or the
// parts [SearchParts] names. The new text goes into the run where the match
// begins and keeps its formatting; a line feed or vertical tab in it becomes a
// line break.
func (p *Presentation) Replace(q textops.Query, with string, opts ...SearchOption) (textops.Report, error) {
	return p.ReplaceContext(context.Background(), q, with, opts...)
}

// ReplaceContext is [Presentation.Replace], abandoned with the error of ctx
// when ctx is done. The paragraphs dealt with by then stay replaced, each of
// them completely, and the report lists them; the others are as they were.
func (p *Presentation) ReplaceContext(ctx context.Context, q textops.Query, with string, opts ...SearchOption) (textops.Report, error) {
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
	parts := searchedParts(opts)
	for _, sp := range p.searched(parts) {
		if !sp.fallback {
			if err := check.Step(); err != nil {
				return report, err
			}
		}
		t := paragraphText(sp.node)
		matches := m.Find(t.text)
		var items []textops.Replacement
		var issues []textops.Issue
		for i := len(matches) - 1; i >= 0; i-- {
			found := matches[i]
			repl := m.Replacement(t.text, found, with)
			hit := textops.Hit{Text: t.text[found.Start:found.End], Part: sp.part, Where: sp.where}
			// The segments are read again: an earlier change moved them.
			if err := replaceSegments(paragraphText(sp.node), found.Start, found.End, repl); err != nil {
				issues = append(issues, textops.Issue{Hit: hit, Code: textops.IssueMarkup})
				continue
			}
			items = append(items, textops.Replacement{Hit: hit, New: repl})
		}
		// The other branch of alternate content is changed with the one that
		// is read, and counted once.
		if !sp.fallback {
			slices.Reverse(items)
			slices.Reverse(issues)
			report.Items = append(report.Items, items...)
			report.Issues = append(report.Issues, issues...)
		}
	}
	return report, check.Err()
}

type invalidText string

func (e invalidText) Error() string { return string(e) }

// replaceSegments puts text in place of the bytes from start to end of a
// paragraph.
func replaceSegments(t paragraphRuns, start, end int, text string) error {
	var hit []segment
	for _, s := range t.segments {
		if s.start < end && s.start+s.size > start {
			hit = append(hit, s)
		}
	}
	if len(hit) == 0 {
		return invalidText("no text there")
	}
	first, last := hit[0], hit[len(hit)-1]
	lines := strings.Split(strings.ReplaceAll(text, "\v", "\n"), "\n")
	if len(lines) > 1 && !first.node.Is(nsA, "r") {
		return invalidText("a line break cannot go there")
	}
	var prefix, suffix string
	if !first.node.Is(nsA, "br") {
		prefix = t.text[first.start:start]
	}
	if !last.node.Is(nsA, "br") {
		suffix = t.text[end : last.start+last.size]
	}
	name := func(local string) string {
		if prefix := first.node.Prefix(); prefix != "" {
			return prefix + ":" + local
		}
		return local
	}
	rPr := ""
	if x := first.node.Child(nsA, "rPr"); !x.IsZero() {
		rPr = string(x.XML())
	}
	run := func(s string) string {
		return "<" + name("r") + ">" + rPr + "<" + name("t") + ">" + markup.Escape(s) + "</" + name("t") + "></" + name("r") + ">"
	}
	single := len(hit) == 1
	if first.node.Is(nsA, "br") {
		if text != "" {
			if _, err := first.node.InsertXMLBefore(run(text)); err != nil {
				return err
			}
		}
	} else {
		head := prefix + lines[0]
		if single && len(lines) == 1 {
			head += suffix
		}
		if err := first.node.Child(nsA, "t").SetText(head); err != nil {
			return err
		}
		at := first.node
		for i, line := range lines[1:] {
			if single && i == len(lines)-2 {
				line += suffix
			}
			br, err := at.InsertXMLAfter("<" + name("br") + ">" + rPr + "</" + name("br") + ">")
			if err != nil {
				return err
			}
			at = br
			if line != "" {
				if at, err = br.InsertXMLAfter(run(line)); err != nil {
					return err
				}
			}
		}
		if head == "" && first.node.Is(nsA, "r") {
			if err := first.node.Remove(); err != nil {
				return err
			}
		}
	}
	for i, s := range hit {
		switch {
		case i == 0 && !first.node.Is(nsA, "br"):
		case i == len(hit)-1 && suffix != "":
			if err := s.node.Child(nsA, "t").SetText(suffix); err != nil {
				return err
			}
		default:
			if err := s.node.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

var _ textops.Extractor = (*Presentation)(nil)
