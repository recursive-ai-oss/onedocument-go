package pages

import (
	"recursiveai.org/go/onedocument/layout"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

// noteRef is a reference to a note, at a position of a paragraph in a run.
type noteRef struct {
	info *noteInfo
	run  markup.Node
	pos  int
}

// mark puts on a fragment the references its lines show.
func (p *paraBlock) annotate(f *frag) {
	if p.separator != 0 && f.line.First {
		f.separator = p.separator
	}
	if len(p.refs) == 0 {
		return
	}
	// Looked up from the runs of the line, so that a paragraph of many notes
	// and many lines does not try each against each.
	if p.refRuns == nil {
		p.refRuns = map[markup.Node][]int{}
		for i, ref := range p.refs {
			p.refRuns[ref.run] = append(p.refRuns[ref.run], i)
		}
	}
	var on []int
	for _, r := range f.line.Runs {
		run, ok := r.Source.(document.Run)
		if !ok || run.IsZero() {
			continue
		}
		// The refs of a run are in the order of their positions.
		in := p.refRuns[run.Node()]
		first, _ := slices.BinarySearchFunc(in, r.Start, func(i, start int) int { return p.refs[i].pos - start })
		for _, i := range in[first:] {
			if p.refs[i].pos >= r.End {
				break
			}
			on = append(on, i)
		}
	}
	slices.Sort(on)
	for _, i := range slices.Compact(on) {
		f.notes = append(f.notes, p.refs[i])
	}
}

// The marks of the Chicago format, doubled, tripled and so on after the last.
var chicago = [...]string{"*", "†", "‡", "§"}

func noteNumber(n int, format string) string {
	if format == "chicago" && n > 0 && n <= len(chicago)*30 {
		return strings.Repeat(chicago[(n-1)%len(chicago)], (n-1)/len(chicago)+1)
	}
	return pageNumber(n, format)
}

// noteMarks numbers the references of the body (ECMA-376 Part 1, 17.11):
// pageOf gives the page a reference is on, which a numbering that restarts on
// each page needs.
func (a *analysis) noteMarks(pageOf func(*noteInfo) int) []string {
	out := make([]string, len(a.refs))
	var next [2]int
	last := [2]struct{ section, page int }{{-1, -1}, {-1, -1}}
	for i, ref := range a.refs {
		if ref.custom {
			continue
		}
		k := 0
		var n document.NoteNumbering
		if ref.endnote {
			k, n = 1, a.sections[ref.section].EndnoteNumbering()
		} else {
			n = a.sections[ref.section].FootnoteNumbering()
		}
		page := 0
		if n.Restart == "eachPage" {
			page = pageOf(ref)
		}
		if next[k] == 0 || n.Restart == "eachSect" && ref.section != last[k].section || n.Restart == "eachPage" && page != last[k].page {
			next[k] = max(1, min(n.Start, 1<<20))
		}
		last[k] = struct{ section, page int }{ref.section, page}
		out[i] = noteNumber(next[k], n.Format)
		next[k]++
	}
	return out
}

// noteMark is the number of a note, as this pass has it.
func (b *builder) noteMark(info *noteInfo) string {
	mark := b.marks[info.index]
	if info.endnote || b.a.sections[info.section].FootnoteNumbering().Restart != "eachPage" {
		return mark
	}
	index, runs := info.index, b.refRuns
	a := b.a
	return b.fact(factKey{what: "note", n: index}, mark, func(m *pageMap) string {
		if m.notes == nil {
			m.notes = a.noteMarks(func(r *noteInfo) int { return m.runs[runs[r.index]] })
		}
		return m.notes[index]
	})
}

// noteBlocks reads the content of a note.
func (b *builder) noteBlocks(info *noteInfo) ([]block, error) {
	notes := b.a.footnotes
	if info.endnote {
		notes = b.a.endnotes
	}
	var content []document.Block
	for bl := range notes[info.id].Blocks() {
		content = append(content, bl)
	}
	saved, fields := b.inNote, b.fields
	b.inNote, b.fields = info, nil
	blocks, err := b.blocks(content, 0, 0)
	b.inNote, b.fields = saved, fields
	return blocks, err
}

// separatorBlock is the paragraph above the notes of one kind, which draws a
// rule.
func (b *builder) separatorBlock(endnote, continuation bool) (*paraBlock, error) {
	kind := NoteSeparator
	if continuation {
		kind = NoteContinuationSeparator
	}
	of := document.FootnoteStory
	if endnote {
		of = document.EndnoteStory
	}
	var pb *paraBlock
	if s, ok := b.doc.NoteSeparator(of, continuation); ok {
		for bl := range s.Blocks() {
			if p, ok := bl.(document.Paragraph); ok {
				var err error
				if pb, err = b.paragraph([]document.Paragraph{p}, 0); err != nil {
					return nil, err
				}
				break
			}
		}
	}
	if pb == nil {
		mark := &layout.Style{}
		s, err := b.shape(layout.Paragraph{Mark: mark})
		if err != nil {
			return nil, err
		}
		pb = &paraBlock{shaped: s, mark: mark}
	}
	pb.separator = kind
	return pb, nil
}

// noteArea is the notes at the foot of one column: what is placed there and
// what is carried to the next.
type noteArea struct {
	frags   []frag
	height  layout.Length
	carried []frag
}

// add puts fragments below those of the area.
func (a *noteArea) add(frags []frag) {
	if len(frags) == 0 {
		return
	}
	base, at := frags[0].y, a.height
	a.frags = slices.Clip(a.frags)
	for _, f := range frags {
		f.y += at - base
		a.frags = append(a.frags, f)
		a.height = f.y + f.h
	}
}

// fitting is the number of fragments that fit in room.
func fitting(frags []frag, room layout.Length) int {
	k := 0
	for k < len(frags) && frags[k].y+frags[k].h-frags[0].y <= room {
		k++
	}
	return k
}

type noteKey struct {
	index int
	width layout.Length
}

func (f *flow) noteFrags(info *noteInfo) []frag {
	key := noteKey{info.index, f.width()}
	if frags, ok := f.b.noteCache[key]; ok {
		return frags
	}
	blocks, err := f.b.noteBlocks(info)
	if err != nil {
		f.err = err
		return nil
	}
	frags, _ := stack(blocks, key.width)
	f.b.noteCache[key] = frags
	return frags
}

func (f *flow) separatorFrags(continuation bool) []frag {
	pb, err := f.b.separatorBlock(false, continuation)
	if err != nil {
		f.err = err
		return nil
	}
	lines, _ := paraLines(pb, 0, f.width(), everything)
	return slices.Clone(lines)
}

// continueEndnotes puts the continuation separator above the endnotes that
// go on at the top of a column (ECMA-376 Part 1, 17.11.1).
func (f *flow) continueEndnotes() {
	pb, err := f.b.separatorBlock(true, true)
	if err != nil {
		f.err = err
		return
	}
	pb.endnote = true
	frags, _ := paraLines(pb, 0, f.width(), everything)
	if len(frags) == 0 {
		return
	}
	last := frags[len(frags)-1]
	// Not where it would leave no room for the notes.
	if height := last.y + last.h; height < (f.bottom-f.y)/2 {
		f.lines(pb, frags, f.y)
		// The column counts as empty still, or a note that does not fit under
		// the separator would move on for ever.
		f.atTop, f.keep, f.emptyY = true, false, f.y
	}
}

// reserve adds the notes of refs to an area that may be room tall (ECMA-376
// Part 1, 17.11.1: a note that does not fit goes on over the page). It fails
// when a reference cannot stay with at least the first line of its note;
// forced, it places what it can.
func (f *flow) reserve(a noteArea, refs []noteRef, room layout.Length, force bool) (noteArea, bool) {
	for _, ref := range refs {
		if ref.info.endnote {
			continue
		}
		note := f.noteFrags(ref.info)
		if len(a.carried) > 0 {
			if !force {
				return a, false
			}
			a.carried = append(slices.Clip(a.carried), note...)
			continue
		}
		var sep []frag
		var sepH layout.Length
		if a.height == 0 {
			sep = f.separatorFrags(false)
			for _, s := range sep {
				sepH += s.h
			}
		}
		k := fitting(note, room-a.height-sepH)
		if k == 0 && len(note) > 0 {
			if !force {
				return a, false
			}
			k = 1
		}
		a.add(sep)
		a.add(note[:k])
		a.carried = note[k:]
	}
	return a, a.height <= room || force
}

// startNotes opens the notes of a new column with what was carried to it.
func (f *flow) startNotes() {
	carried := f.area.carried
	f.area = noteArea{}
	if len(carried) == 0 || f.stopped() {
		return
	}
	sep := f.separatorFrags(true)
	var sepH layout.Length
	for _, s := range sep {
		sepH += s.h
	}
	k := max(1, fitting(carried, f.bottom-f.y-sepH))
	f.area.add(sep)
	f.area.add(carried[:k])
	f.area.carried = carried[k:]
}

// flushNotes draws the notes of the column that is being left.
func (f *flow) flushNotes() {
	a := f.area
	if a.height == 0 || f.page == nil {
		return
	}
	f.area = noteArea{carried: a.carried}
	if f.probe {
		return
	}
	y := f.bottom - a.height
	if f.sec.footnotes.Position == "beneathText" {
		y = min(y, f.y)
	}
	emit(a.frags, f.left+f.sec.cols[f.col].X, y, sink{lines: &f.page.Footnotes, tables: &f.page.NoteTables,
		fills: &f.fills, decorations: &f.page.Decorations, colWidth: f.width()})
}

// separatorRule draws the rule of a separator fragment: a short one above the
// notes of a page, a full one above a note carried over.
func (s sink) separatorRule(f *frag, x, top layout.Length) {
	width := s.colWidth
	if f.separator == NoteSeparator {
		width = min(width, 144*layout.Point)
	}
	r := layout.Rect{X: x, Y: top + f.h/2, Width: width, Height: layout.Point / 2}
	*s.decorations = append(*s.decorations, Decoration{Kind: f.separator, Rect: r})
	s.fill(layered{layout.Fill{Rect: r, Color: "000000"}, layerBorder}, 0, 0)
}

// endnotes returns the blocks of the endnotes that are due after section i:
// those of the section where they stand at its end, else all of them after the
// last (ECMA-376 Part 1, 17.11.22).
func (b *builder) endnotes(i int) ([]block, error) {
	a := b.a
	last := i == len(a.parts)-1
	atSection := a.sections[i].EndnoteNumbering().Position == "sectEnd"
	if !atSection && !last || a.sections[i].Setup().NoEndnotes {
		return nil, nil
	}
	var out []block
	for _, ref := range a.refs {
		if !ref.endnote || b.shown[ref.index] || ref.section > i {
			continue
		}
		b.shown[ref.index] = true
		if len(out) == 0 {
			sep, err := b.separatorBlock(true, false)
			if err != nil {
				return nil, err
			}
			sep.endnote = true
			out = append(out, sep)
		}
		blocks, err := b.noteBlocks(ref)
		if err != nil {
			return nil, err
		}
		for _, bl := range blocks {
			if p, ok := bl.(*paraBlock); ok {
				p.endnote = true
			}
		}
		out = append(out, blocks...)
		if len(out) > 100_000 {
			b.note("layout.note-truncated")
			break
		}
	}
	return out, nil
}

// rowNotes are the references in the cells of a row.
func rowNotes(r *rowLayout) []noteRef {
	var out []noteRef
	for _, c := range r.cells {
		for _, f := range c.frags {
			out = append(out, f.notes...)
		}
	}
	return out
}
