package layout

import (
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onefont"
)

// BreakKind is the break a line ends at.
type BreakKind uint8

// The break kinds.
const (
	// SoftBreak is a line that ends because the next word does not fit, or
	// because the paragraph does.
	SoftBreak BreakKind = iota
	LineBreak
	PageBreak
	ColumnBreak
)

// RunKind says what a [Run] draws.
type RunKind uint8

// The run kinds.
const (
	TextRun RunKind = iota
	TabRun
	// HyphenRun is the hyphen of a word broken at an optional hyphen.
	HyphenRun
	ObjectRun
	LabelRun
)

// Glyph is one glyph of a run. X is from the left of the run, Y from its
// baseline, upwards.
type Glyph struct {
	ID            onefont.GlyphID
	X, Y, Advance Length
	// Cluster is where in the Text of the run the characters the glyph shows
	// start, in bytes. Glyphs of one cluster have the same value.
	Cluster int
}

// Run is a stretch of a line in one face and style, in the order it is drawn.
type Run struct {
	Kind RunKind
	// X and Width are the run's place in the line.
	X, Width Length
	// Text is the characters of the run in logical order.
	Text  string
	Style *Style
	// Face draws the glyphs at the size Size, Raise above the line's baseline.
	Face        *onefont.Face
	Family      string
	Size, Raise Length
	Glyphs      []Glyph
	// Leader is that of the tab a TabRun moves to.
	Leader      string
	RightToLeft bool
	// Source is that of the run's span, and Start and End the characters of it
	// that the run draws, counted from the span's Start.
	Source     any
	Start, End int
}

// Word is what stands between spaces and tabs.
type Word struct {
	Text string
	// X and Right are the edges of the word's advances.
	X, Right Length
}

// Line is one line of a paragraph. From [Shaped.Line] its positions are from
// the top left of the paragraph's text area; in the result of a layout they are
// from the top left of the page.
type Line struct {
	// Left is the start of the line's room and Width what the indents leave.
	Left, Width Length
	// X and Right are the edges of the words; both are zero without one.
	X, Right Length
	// Top and Height are the room the line takes, spacing included, and
	// Baseline where its text stands.
	Top, Height, Baseline Length
	// Text is the visible characters in logical order, tabs as "\t", without
	// trailing spaces. The label is not part of it.
	Text  string
	Words []Word
	// Label is the list number or bullet shown before the line.
	Label *Word
	// Fonts are the families that drew the characters, in order of first use.
	Fonts []string
	// Runs are what is drawn, from left to right.
	Runs  []Run
	Break BreakKind
	// Equations are the equations on the line, from left to right, and Strokes
	// the lines of theirs that are not along the axes.
	Equations []Equation
	Strokes   []Stroke
	// First and Last mark the first and last line of the paragraph.
	First, Last bool
	// Next is the position the following line starts at.
	Next int
	// Column is the column of the page, from 0.
	Column int
	// Source is what the line is of, as the caller of the text core describes
	// it; nil for a line of the core alone. Package pages sets the
	// document.Paragraph.
	Source any
	// Number is the line's number in the margin, 0 for an unnumbered line.
	Number int
}

// Shift moves a line, with all that it draws.
func (l *Line) Shift(dx, dy Length) {
	l.Left += dx
	l.Top += dy
	l.Baseline += dy
	if len(l.Words) > 0 {
		l.X += dx
		l.Right += dx
	}
	for i := range l.Words {
		l.Words[i].X += dx
		l.Words[i].Right += dx
	}
	if l.Label != nil {
		l.Label.X += dx
		l.Label.Right += dx
	}
	for i := range l.Runs {
		l.Runs[i].X += dx
	}
	for i := range l.Equations {
		l.Equations[i].X += dx
	}
	for i := range l.Strokes {
		s := &l.Strokes[i]
		s.X1, s.Y1, s.X2, s.Y2 = s.X1+dx, s.Y1+dy, s.X2+dx, s.Y2+dy
	}
}

// Clone is a copy that can be moved without moving l.
func (l *Line) Clone() *Line {
	c := *l
	c.Words = slices.Clone(l.Words)
	c.Runs = slices.Clone(l.Runs)
	c.Equations, c.Strokes = slices.Clone(l.Equations), slices.Clone(l.Strokes)
	if l.Label != nil {
		w := *l.Label
		c.Label = &w
	}
	return &c
}

func (s *Shaped) runOf(it *item) Run {
	r := Run{Style: it.style, Face: it.entry.get(), Family: it.entry.family, Size: it.size, Raise: it.raise, RightToLeft: it.rtl}
	if it.span >= 0 {
		r.Source = s.p.Spans[it.span].Source
	}
	return r
}

const defaultTabInterval = 36 * Point

// nextStop returns the first stop after x, and whether the paragraph itself
// states it (ECMA-376 Part 1, 17.3.1.37 and 17.15.1.25).
func (s *Shaped) nextStop(x Length, first bool) (stop Length, tab Tab, stated bool) {
	last := Length(0)
	for _, t := range s.p.Tabs {
		if t.Kind == TabClear || t.Kind == TabBar {
			continue
		}
		last = max(last, t.Position)
		if t.Position > x && (!stated || t.Position < stop) {
			stop, tab, stated = t.Position, t, true
		}
	}
	// A hanging indent is a stop at the indent.
	if h := s.p.IndentStart; first && s.p.FirstLine < 0 && h > x && (!stated || h < stop) {
		stop, tab, stated = h, Tab{Position: h}, true
	}
	if stated {
		return stop, tab, true
	}
	step := s.p.TabInterval
	if step <= 0 {
		step = defaultTabInterval
	}
	from := max(x, last)
	k := from / step
	if from < 0 && from%step != 0 {
		k--
	}
	stop = (k + 1) * step
	return stop, Tab{Position: stop}, false
}

// tabWidth is the room the tab at cluster i takes when it starts at x and the
// line ends at cluster end at the latest.
func (s *Shaped) tabWidth(i, end int, x Length, t Tab, room Length) Length {
	if t.Kind == TabStart {
		return max(0, t.Position-x)
	}
	// The text the stop aligns: up to the next tab or break, without trailing
	// spaces, and for a decimal stop up to the point.
	var seg, spaces Length
	for j := i + 1; j < end && seg <= room; j++ {
		c := &s.clusters[j]
		if c.kind == kTab || c.kind.isBreak() || t.Kind == TabDecimal && s.shown[c.a] == '.' {
			break
		}
		if c.kind == kSpace {
			spaces += c.adv
			continue
		}
		seg += spaces + c.adv
		spaces = 0
	}
	if t.Kind == TabCenter {
		seg /= 2
	}
	return max(0, t.Position-seg-x)
}

// placedLabel is where the label of the first line stands.
func (s *Shaped) placedLabel() (x, textStart Length) {
	pos := s.p.IndentStart + s.p.FirstLine
	x = pos
	switch s.p.Label.Align {
	case AlignEnd:
		x -= s.labelWidth
	case AlignCenter:
		x -= s.labelWidth / 2
	}
	after := x + s.labelWidth
	switch s.p.Label.Suffix {
	case SuffixIndent:
		return x, max(after, s.p.IndentStart)
	case SuffixNothing:
		return x, after
	case SuffixSpace:
		it := &s.label[len(s.label)-1]
		var w Length
		if face := it.entry.get(); face != nil {
			upem := int64(max(it.entry.metrics.UnitsPerEm, 1))
			w = Length(mulDiv(int64(face.Advance(face.GlyphIndex(' '))), int64(it.size), upem))
		}
		return x, after + w
	}
	stop, _, _ := s.nextStop(after, true)
	return x, stop
}

// Len is the position past the last line.
func (s *Shaped) Len() int {
	if s.long != nil {
		return s.long.total()
	}
	return len(s.clusters)
}

// Line breaks off the line that starts at position at, 0 for the first, in a
// text area of the given width. Its Next is where the following line starts,
// and Last tells that there is none. The widths of the lines of a paragraph
// need not be equal.
func (s *Shaped) Line(at int, width Length) Line {
	if s.long != nil {
		l, _ := s.long.line(at, func(s *Shaped, at int) (Line, bool) { return s.Line(at, width), true })
		return l
	}
	n := len(s.clusters)
	at = max(0, min(at, n))
	s = s.fitMath(at, width)
	first := at == 0
	start := s.p.IndentStart
	if first {
		start += s.p.FirstLine
	}
	var labelX Length
	hasLabel := first && len(s.label) > 0
	if hasLabel {
		labelX, start = s.placedLabel()
	}
	limit := width - s.p.IndentEnd

	// Find where the line ends.
	x, room := start, limit
	lastBreak, end := -1, n
	// past is the tab whose stop lies beyond the margin: the word after it
	// stays on the line, as Word before 2013 keeps it.
	past := -1
	brk := SoftBreak
	i := at
scan:
	for ; i < n; i++ {
		c := &s.clusters[i]
		if i > past+1 && c.brk {
			past = -1
		}
		if i > at && c.brk {
			prev := &s.clusters[i-1]
			if prev.kind != kSoftHyphen || x+s.hyphens[prev.item].Width <= room {
				lastBreak = i
			}
		}
		switch c.kind {
		case kLineBreak, kPageBreak, kColumnBreak:
			brk = BreakKind(c.kind-kLineBreak) + LineBreak
			end = i + 1
			break scan
		case kTab:
			stop, t, stated := s.nextStop(x, first)
			if s.p.TabsWithinWidth && stated && stop > width {
				if t.Kind == TabStart {
					// Past the margin it counts as a default stop.
					stated = false
				} else {
					t, stop = Tab{Kind: TabEnd, Position: width, Leader: t.Leader}, width
				}
			}
			if stop > room {
				// A stop of the paragraph's own may lie past the indent; a
				// default one that does ends the line.
				if stated {
					room = stop
					if t.Kind == TabStart && stop > width {
						past = i
					}
				} else if i > at {
					lastBreak = i
					break scan
				}
			}
			x += s.tabWidth(i, n, x, t, room)
		case kSpace:
			x += c.adv
		case kSoftHyphen:
		default:
			if x+c.adv > room && i > at && past < 0 {
				break scan
			}
			x += c.adv
		}
	}
	if i < n && brk == SoftBreak {
		if lastBreak > at {
			end = lastBreak
		} else {
			end = max(i, at+1)
		}
	}
	return s.set(at, end, brk, width, start, room, labelX, hasLabel)
}

// set places the clusters at to end on a line.
func (s *Shaped) set(at, end int, brk BreakKind, width, start, room, labelX Length, hasLabel bool) Line {
	n := len(s.clusters)
	first := at == 0
	l := Line{Break: brk, First: first, Next: end, Left: s.p.IndentStart, Width: max(0, width-s.p.IndentStart-s.p.IndentEnd)}
	l.Last = end == n && brk == SoftBreak
	if s.p.RightToLeft {
		l.Left = s.p.IndentEnd
	}

	// trim is the end without the spaces and the break that hang.
	trim := end
	for trim > at && (s.clusters[trim-1].kind == kSpace || s.clusters[trim-1].kind.isBreak()) {
		trim--
	}
	hyphen := brk == SoftBreak && end < n && end > at && s.clusters[end-1].kind == kSoftHyphen

	adv := make([]Length, end-at)
	x := start
	lastTab := at - 1
	leaders := map[int]string{}
	for i := at; i < end; i++ {
		c := &s.clusters[i]
		a := c.adv
		switch {
		case c.kind == kTab:
			_, t, stated := s.nextStop(x, first)
			if s.p.TabsWithinWidth && stated && t.Kind != TabStart && t.Position > width {
				t = Tab{Kind: TabEnd, Position: width, Leader: t.Leader}
			}
			a = s.tabWidth(i, end, x, t, room)
			leaders[i] = t.Leader
			lastTab = i
		case c.kind.isBreak():
			a = 0
		case hyphen && i == end-1:
			a = s.hyphens[c.item].Width
		}
		adv[i-at] = a
		x += a
	}
	used := Length(0)
	for i := at; i < trim; i++ {
		used += adv[i-at]
	}

	// Justification and alignment.
	extra := width - s.p.IndentEnd - start - used
	shift := Length(0)
	ending := end == n && brk == SoftBreak || brk == PageBreak || brk == ColumnBreak
	switch s.p.Align {
	case AlignCenter:
		shift = extra / 2
	case AlignEnd:
		shift = extra
	case AlignJustify:
		if extra > 0 && !ending && (brk != LineBreak || !s.p.NoExpandBeforeBreak) {
			var gaps []int
			for i := max(at, lastTab+1); i < trim; i++ {
				if s.clusters[i].kind == kSpace {
					gaps = append(gaps, i)
				}
			}
			if len(gaps) == 0 {
				for i := max(at, lastTab+1); i < trim-1; i++ {
					if isEastAsian(s.shown[s.clusters[i].a]) {
						gaps = append(gaps, i)
					}
				}
			}
			spread(adv, at, gaps, extra)
			if len(gaps) > 0 {
				used += extra
			}
		}
	case AlignDistribute:
		if extra > 0 && trim-at > 1 {
			var gaps []int
			for i := max(at, lastTab+1); i < trim-1; i++ {
				gaps = append(gaps, i)
			}
			spread(adv, at, gaps, extra)
			if len(gaps) > 0 {
				used += extra
			}
		}
	}

	if m := s.mathAt(at); m != nil && m.options.Settings.DisplayDefaults {
		shift = s.mathShift(m, width, start, used)
	}

	// Order the clusters as they are seen (UAX #9, L1 and L2).
	base := uint8(0)
	if s.p.RightToLeft {
		base = 1
	}
	levels := make([]uint8, end-at)
	order := make([]int, trim-at)
	top, bottom := uint8(0), uint8(255)
	for i := at; i < end; i++ {
		c := &s.clusters[i]
		v := c.level
		if i >= trim || c.kind == kTab {
			v = base
		}
		levels[i-at] = v
		if i < trim {
			order[i-at] = i
			top, bottom = max(top, v), min(bottom, v|1)
		}
	}
	for v := top; v >= bottom && v > 0; v-- {
		for i := 0; i < len(order); {
			if levels[order[i]-at] < v {
				i++
				continue
			}
			j := i
			for j < len(order) && levels[order[j]-at] >= v {
				j++
			}
			slices.Reverse(order[i:j])
			i = j
		}
	}

	// Positions from the left of the text area.
	pos := make([]Length, end-at)
	left := start + shift
	if s.p.RightToLeft {
		left = width - start - shift - used
	}
	p := left
	for _, i := range order {
		pos[i-at] = p
		p += adv[i-at]
	}
	// What hangs goes past the end of the line.
	if s.p.RightToLeft {
		p = left
		for i := trim; i < end; i++ {
			p -= adv[i-at]
			pos[i-at] = p
		}
	} else {
		for i := trim; i < end; i++ {
			pos[i-at] = p
			p += adv[i-at]
		}
	}

	s.words(&l, at, trim, pos, adv, hyphen && trim == end)
	s.runs(&l, at, end, trim, order, pos, adv, leaders, hyphen)
	if hasLabel {
		s.addLabel(&l, width, labelX+shift)
	}
	s.expandMath(&l)
	s.measure(&l, at, end, hasLabel)
	return l
}

// spread shares extra among the clusters listed.
func spread(adv []Length, at int, gaps []int, extra Length) {
	for k, i := range gaps {
		n := Length(len(gaps))
		adv[i-at] += extra*Length(k+1)/n - extra*Length(k)/n
	}
}

// words collects the words and the text of a line.
func (s *Shaped) words(l *Line, at, trim int, pos, adv []Length, hyphen bool) {
	var line, word strings.Builder
	var w Word
	open := false
	flush := func() {
		if open {
			w.Text = word.String()
			l.Words = append(l.Words, w)
			word.Reset()
			open = false
		}
	}
	for i := at; i < trim; i++ {
		c := &s.clusters[i]
		switch c.kind {
		case kSpace, kTab:
			flush()
			if c.kind == kTab {
				line.WriteByte('\t')
			} else {
				line.WriteByte(' ')
			}
			continue
		case kObject:
			// An object is not a character: it separates words.
			flush()
			continue
		case kSoftHyphen:
			if !hyphen || i != trim-1 {
				continue
			}
		}
		a := pos[i-at]
		b := a + adv[i-at]
		if !open {
			w, open = Word{X: a, Right: b}, true
		}
		w.X, w.Right = min(w.X, a), max(w.Right, b)
		text := ""
		switch c.kind {
		case kSoftHyphen:
			text = "-"
		case kText:
			text = string(s.shown[c.a:c.b])
		}
		word.WriteString(text)
		line.WriteString(text)
	}
	flush()
	l.Text = line.String()
	for i, w := range l.Words {
		if i == 0 || w.X < l.X {
			l.X = w.X
		}
		if i == 0 || w.Right > l.Right {
			l.Right = w.Right
		}
	}
}

// runs collects what a line draws, from left to right.
func (s *Shaped) runs(l *Line, at, end, trim int, order []int, pos, adv []Length, leaders map[int]string, hyphen bool) {
	for i := at; i < trim; i++ {
		c := &s.clusters[i]
		if c.kind == kText || c.kind == kObject {
			if f := s.items[c.item].entry.family; c.kind == kText && !slices.Contains(l.Fonts, f) {
				l.Fonts = append(l.Fonts, f)
			}
		}
	}
	all := order
	for i := trim; i < end; i++ {
		if !s.clusters[i].kind.isBreak() {
			if s.p.RightToLeft {
				all = slices.Insert(all, 0, i)
			} else {
				all = append(all, i)
			}
		}
	}
	l.Runs = make([]Run, 0, 2)
	for k := 0; k < len(all); {
		i := all[k]
		c := &s.clusters[i]
		it := &s.items[c.item]
		if c.kind == kSoftHyphen {
			if hyphen && i == end-1 {
				r := s.hyphens[c.item]
				r.X = pos[i-at]
				r.Start = s.p.Spans[it.span].Start + int(s.runeAt[c.a])
				r.End = r.Start + 1
				l.Runs = append(l.Runs, r)
			}
			k++
			continue
		}
		r := s.runOf(it)
		r.X = pos[i-at]
		switch c.kind {
		case kTab:
			r.Kind, r.Leader = TabRun, leaders[i]
		case kObject:
			r.Kind = ObjectRun
		}
		lo, hi := c.a, c.b
		size := 0
		for _, i := range all[k:] {
			if d := &s.clusters[i]; d.item == c.item {
				size += int(d.g1 - d.g0)
			} else {
				break
			}
		}
		r.Glyphs = make([]Glyph, 0, size)
		j := k
		for ; j < len(all); j++ {
			d := &s.clusters[all[j]]
			if d.item != c.item || d.kind == kSoftHyphen || (d.kind == kTab) != (c.kind == kTab) {
				break
			}
			x := pos[all[j]-at]
			for _, g := range s.glyphs[d.g0:d.g1] {
				// The rune of the cluster for now: its place in the text is
				// known when the run is complete.
				r.Glyphs = append(r.Glyphs, Glyph{ID: g.id, X: x - r.X + g.x, Y: g.y, Advance: g.adv, Cluster: int(d.a)})
				x += g.adv
			}
			r.Width = pos[all[j]-at] + adv[all[j]-at] - r.X
			lo, hi = min(lo, d.a), max(hi, d.b)
		}
		r.Text = string(s.shown[lo:hi])
		offsets := make([]int, hi-lo)
		for n, at := 0, 0; n < len(offsets); n++ {
			offsets[n] = at
			at += utf8.RuneLen(s.shown[lo+n])
		}
		for n := range r.Glyphs {
			r.Glyphs[n].Cluster = offsets[r.Glyphs[n].Cluster-lo]
		}
		if it.span >= 0 {
			r.Start = s.p.Spans[it.span].Start + int(s.runeAt[lo])
			r.End = r.Start + hi - lo
		}
		l.Runs = append(l.Runs, r)
		k = j
	}
}

func (s *Shaped) addLabel(l *Line, width, x Length) {
	if s.p.RightToLeft {
		x = width - x - s.labelWidth
	}
	l.Label = &Word{Text: s.p.Label.Text, X: x, Right: x + s.labelWidth}
	for i := range s.labelRuns {
		part := &s.labelRuns[i]
		r := s.runOf(&s.label[i])
		r.Kind, r.Text, r.X, r.Width = LabelRun, part.text, x, part.width
		p := Length(0)
		for _, g := range part.glyphs {
			r.Glyphs = append(r.Glyphs, Glyph{ID: g.id, X: p + g.x, Y: g.y, Advance: g.adv})
			p += g.adv
		}
		l.Runs = append(l.Runs, r)
		x += part.width
	}
}

// measure gives a line its height and baseline.
func (s *Shaped) measure(l *Line, at, end int, hasLabel bool) {
	var asc, desc Length
	found := false
	add := func(it *item) {
		asc, desc, found = max(asc, it.asc), max(desc, it.desc), true
	}
	for i := at; i < end; i++ {
		if c := &s.clusters[i]; !c.kind.isBreak() {
			add(&s.items[c.item])
		}
	}
	if hasLabel {
		for i := range s.label {
			add(&s.label[i])
		}
	}
	// The paragraph mark counts on the line that holds it, and gives a display
	// equation the height of a line of text at least. A paragraph that states no
	// mark has none to count beside its text: the default font only stands in on
	// a line with nothing else.
	if !found || l.Last && s.p.Mark != nil || s.mathAt(at) != nil {
		add(&s.markItem)
	}
	natural := asc + desc
	h, base := natural, asc
	switch sp := s.p.Spacing; sp.Rule {
	case SpacingExactly:
		h = max(0, sp.Height)
		if natural > 0 {
			base = Length(mulDiv(int64(h/100), int64(asc), int64(natural))) * 100
		}
	case SpacingAtLeast:
		if sp.Height > natural {
			h, base = sp.Height, asc+sp.Height-natural
		}
	default:
		if sp.Multiple > 0 && sp.Multiple != 240 {
			h = scale(natural, min(sp.Multiple, 240*132), 240)
			// More than a line adds its room below the text, less takes it
			// from above.
			if h < natural {
				base = asc - (natural - h)
			}
		}
	}
	if g := s.p.GridPitch; g > 0 && s.p.Spacing.Rule != SpacingExactly && h > 0 {
		full := (h + g - 1) / g * g
		base += full - h
		h = full
	}
	l.Height, l.Baseline = h, base
}

// Widths returns the narrowest width the paragraph can be set in without
// breaking a word, and the width it takes when nothing wraps.
func (s *Shaped) Widths() (narrowest, widest Length) {
	if s.long != nil {
		return s.long.widths()
	}
	indent := max(0, s.p.IndentStart+s.p.IndentEnd)
	first := max(0, s.p.FirstLine)
	var word, spaces Length
	for i := range s.clusters {
		c := &s.clusters[i]
		if c.brk || c.kind.isBreak() {
			word, spaces = 0, 0
		}
		switch {
		case c.kind == kSpace:
			spaces += c.adv
		case !c.kind.isBreak():
			word += spaces + c.adv
			spaces = 0
		}
		narrowest = max(narrowest, word)
	}
	for at := 0; ; {
		const wide = 1 << 45
		tmp := *s
		tmp.p.Align, tmp.p.RightToLeft = AlignStart, false
		l := tmp.Line(at, wide)
		if len(l.Words) > 0 {
			widest = max(widest, l.Right+max(0, s.p.IndentEnd))
		}
		if l.Next >= len(s.clusters) || l.Next <= at {
			break
		}
		at = l.Next
	}
	return narrowest + indent + first, max(widest, narrowest+indent+first)
}
