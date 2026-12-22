package layout

import (
	"slices"
	"strconv"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

// section is what a section says about its pages.
type section struct {
	s     *document.Section
	index int
	setup document.PageSetup

	width, height, left, right Length
	// cols are the columns, x from the left margin.
	cols  []Column
	textW Length
	pitch Length

	// Line numbering (ECMA-376 Part 1, 17.6.8).
	countBy, skip int
	restart       string
	distance      Length
	borders       markup.Node
}

func clampTwips(t document.Twips, lo, hi int) Length {
	return Length(max(lo, min(int(t), hi))) * twip
}

// maxPage is the largest page side, 22 inches being the largest Word offers.
const maxPage = 1 << 20

func newSection(s *document.Section) *section {
	p := s.Setup()
	sec := &section{s: s, index: s.Index(), setup: p,
		width: clampTwips(p.Width, 144, maxPage), height: clampTwips(p.Height, 144, maxPage),
		left: clampTwips(p.Margins.Left, -maxPage, maxPage), right: clampTwips(p.Margins.Right, -maxPage, maxPage),
	}
	sec.textW = max(Point, sec.width-sec.left-sec.right-clampTwips(p.Margins.Gutter, 0, maxPage))
	switch p.GridType {
	case "lines", "linesAndChars", "snapToChars":
		sec.pitch = clampTwips(p.LinePitch, 0, maxPage)
	}
	if len(p.Unequal) > 0 {
		var x Length
		for _, c := range p.Unequal[:min(len(p.Unequal), 45)] {
			w := clampTwips(c.Width, 0, maxPage)
			sec.cols = append(sec.cols, Column{x, max(Point, w)})
			x += w + clampTwips(c.Space, 0, maxPage)
		}
	} else {
		n := Length(max(1, min(p.Columns, 45)))
		space := clampTwips(p.ColumnSpace, 0, maxPage)
		w := max(Point, (sec.textW-space*(n-1))/n)
		for i := range n {
			sec.cols = append(sec.cols, Column{i * (w + space), w})
		}
	}
	if p.RightToLeft {
		for i := range sec.cols {
			sec.cols[i].X = sec.textW - sec.cols[i].X - sec.cols[i].Width
		}
	}

	node := s.Node()
	if node.IsZero() {
		return sec
	}
	space := node.NamespaceURI()
	attr := func(n markup.Node, local string) string {
		v, _ := n.Attr(space, local)
		return v
	}
	number := func(n markup.Node, local string, def int) int {
		if v, err := strconv.Atoi(attr(n, local)); err == nil {
			return max(0, min(v, maxPage))
		}
		return def
	}
	if ln := node.Child(space, "lnNumType"); !ln.IsZero() {
		sec.countBy = number(ln, "countBy", 0)
		// start is the number of line numbers skipped ([MS-OI29500] 2.1.215).
		sec.skip = number(ln, "start", 0)
		sec.restart = attr(ln, "restart")
		sec.distance = Length(number(ln, "distance", 360)) * twip
	}
	sec.borders = node.Child(space, "pgBorders")
	return sec
}

// story is a header or footer laid out.
type story struct {
	frags  []frag
	height Length
}

type storyKey struct {
	node  markup.Node
	width Length
}

func (b *builder) story(s *document.Story, width Length) (*story, error) {
	key := storyKey{s.Node(), width}
	if st := b.stories[key]; st != nil {
		return st, nil
	}
	var content []document.Block
	for bl := range s.Blocks() {
		content = append(content, bl)
	}
	fields := b.fields
	b.fields = nil
	blocks, err := b.blocks(content, 0, 0)
	b.fields = fields
	if err != nil {
		return nil, err
	}
	st := &story{}
	st.frags, st.height = stack(blocks, width)
	b.stories[key] = st
	return st, nil
}

// flow puts blocks on pages.
type flow struct {
	b        *builder
	res      *Result
	maxPages int
	// probe is a trial on a page that is thrown away, to see whether the
	// content fits; failed says that it does not.
	probe, failed, full bool
	err                 error

	page *Page
	// fills are those of the body of the page.
	fills [layers][]Fill
	sec   *section
	// left is the left margin of the page, and first whether it is the first of
	// its section.
	left      Length
	printedNo int
	closed    *Page

	// The region of the columns being filled: it starts below any section
	// above it on the page.
	y, regionTop, bottom, regionMax Length
	col                             int

	prev spacing
	// atTop is set where nothing is above in the column, and keep where space
	// before a paragraph stays there.
	atTop, keep bool
	lineNo      int
}

func (f *flow) stopped() bool { return f.failed || f.full || f.err != nil }

func (f *flow) run() error {
	d := f.b.doc
	sections, err := d.Sections()
	if err != nil {
		return err
	}
	body, err := d.Body()
	if err != nil {
		return err
	}
	if body == nil {
		return errNoBody
	}
	var parts [][]document.Block
	var part []document.Block
	for bl := range body.Blocks() {
		part = append(part, bl)
		if p, ok := bl.(document.Paragraph); ok && !sectionBreak(p).IsZero() && len(parts) < len(sections)-1 {
			parts, part = append(parts, part), nil
		}
	}
	parts = append(parts, part)

	for i, content := range parts {
		sec := newSection(sections[i])
		blocks, err := f.b.blocks(content, sec.pitch, 0)
		if err != nil {
			return err
		}
		f.startSection(sec)
		if !f.stopped() && i+1 < len(parts) && len(sec.cols) > 1 && sections[i+1].Setup().Type == document.Continuous {
			f.balanced(blocks)
		} else {
			f.place(blocks)
		}
		if f.err != nil {
			return f.err
		}
		if f.full {
			break
		}
	}
	f.closePage()
	return f.err
}

func (f *flow) startSection(sec *section) {
	if f.stopped() {
		return
	}
	old := f.sec
	if old != nil {
		same := old.width == sec.width && old.height == sec.height
		switch sec.setup.Type {
		case document.Continuous:
			if same {
				f.endRegion()
				f.sec, f.col = sec, 0
				f.y = max(f.y, f.regionMax)
				f.regionTop, f.regionMax = f.y, f.y
				f.left = f.marginLeft(sec, f.page.Number)
				f.restartLines("newSection")
				return
			}
		case document.NextColumn:
			if same && len(old.cols) == len(sec.cols) && f.col+1 < len(sec.cols) {
				f.regionMax = max(f.regionMax, f.y)
				f.sec = sec
				f.col++
				f.y, f.atTop, f.keep = f.regionTop, true, true
				f.restartLines("newSection")
				return
			}
		}
		f.closePage()
	}
	f.sec = sec
	printed := 1
	if f.page != nil {
		printed = f.printedNo + 1
	}
	if v, ok := sec.setup.PageNumberStart.Get(); ok {
		printed = max(0, min(v, 1<<30))
	}
	// A section that starts on an odd or even page may need a blank one first.
	if old != nil && (sec.setup.Type == document.OddPage && printed%2 == 0 || sec.setup.Type == document.EvenPage && printed%2 == 1) {
		if _, restart := sec.setup.PageNumberStart.Get(); !restart {
			f.startPage(printed, true, true)
			f.closePage()
			printed++
		}
	}
	f.restartLines("newSection")
	if old == nil {
		f.lineNo = sec.skip
	}
	f.startPage(printed, true, false)
	f.prev, f.keep = spacing{}, true
}

func (f *flow) restartLines(when string) {
	if f.sec.restart == when {
		f.lineNo = f.sec.skip
	}
}

func (f *flow) marginLeft(sec *section, printed int) Length {
	left := sec.left
	if f.b.settings.MirrorMargins && printed%2 == 0 {
		left = sec.right
	}
	if !f.b.settings.GutterAtTop && !(f.b.settings.MirrorMargins && printed%2 == 0) {
		left += clampTwips(sec.setup.Margins.Gutter, 0, maxPage)
	}
	return left
}

func (f *flow) startPage(printed int, first, blank bool) {
	if f.stopped() {
		return
	}
	if len(f.res.Pages) >= f.maxPages {
		f.full = true
		f.b.note("layout.page-limit")
		return
	}
	if err := f.b.ctx.Err(); err != nil {
		f.err = err
		return
	}
	sec := f.sec
	p := &Page{Number: len(f.res.Pages) + 1, Printed: pageNumber(printed, sec.setup.PageNumberFormat), Blank: blank,
		Width: sec.width, Height: sec.height, Section: sec.index}
	f.page, f.printedNo = p, printed
	f.res.Pages = append(f.res.Pages, p)
	f.left = f.marginLeft(sec, printed)

	m := sec.setup.Margins
	top, bottom := clampTwips(m.Top, -maxPage, maxPage), clampTwips(m.Bottom, -maxPage, maxPage)
	if f.b.settings.GutterAtTop {
		top += clampTwips(m.Gutter, 0, maxPage)
	}
	// A negative margin keeps the body where it says, whatever the header
	// needs (ECMA-376 Part 1, 17.6.11).
	bodyTop, bodyBottom := max(top, -top), sec.height-max(bottom, -bottom)
	var under [layers][]Fill
	typ := sec.s.PageType(first, printed)
	if h, ok := sec.s.Header(typ); ok {
		if st := f.story(h, sec.textW); st != nil {
			y := clampTwips(m.Header, 0, maxPage)
			emit(st.frags, f.left, y, sink{lines: &p.Header, tables: &p.HeaderTables, fills: &under})
			if top >= 0 {
				bodyTop = max(bodyTop, y+st.height)
			}
		}
	}
	if h, ok := sec.s.Footer(typ); ok {
		if st := f.story(h, sec.textW); st != nil {
			y := sec.height - clampTwips(m.Footer, 0, maxPage) - st.height
			emit(st.frags, f.left, y, sink{lines: &p.Footer, tables: &p.FooterTables, fills: &under})
			if bottom >= 0 {
				bodyBottom = min(bodyBottom, y)
			}
		}
	}
	for _, l := range under {
		p.Fills = append(p.Fills, l...)
	}
	bodyBottom = max(bodyBottom, bodyTop)
	p.Content = Rect{f.left, bodyTop, sec.textW, bodyBottom - bodyTop}
	for _, c := range sec.cols {
		p.Columns = append(p.Columns, Column{f.left + c.X, c.Width})
	}
	f.fills = [layers][]Fill{}
	f.y, f.regionTop, f.regionMax, f.bottom = bodyTop, bodyTop, bodyTop, bodyBottom
	f.col, f.atTop = 0, true
	if sec.restart == "" || sec.restart == "newPage" {
		f.lineNo = sec.skip
	}
}

func (f *flow) story(s *document.Story, width Length) *story {
	st, err := f.b.story(s, width)
	if err != nil {
		f.err = err
	}
	return st
}

// endRegion draws what belongs to the columns that are being left.
func (f *flow) endRegion() {
	f.regionMax = max(f.regionMax, f.y)
	if f.probe || f.page == nil || !f.sec.setup.ColumnSeparator || f.col == 0 {
		return
	}
	for i := 1; i <= f.col && i < len(f.sec.cols); i++ {
		a, b := f.sec.cols[i-1], f.sec.cols[i]
		if b.X < a.X {
			a, b = b, a
		}
		x := f.left + (a.X+a.Width+b.X)/2
		r := Rect{x - Point/4, f.regionTop, Point / 2, f.regionMax - f.regionTop}
		f.page.Decorations = append(f.page.Decorations, Decoration{Kind: ColumnSeparator, Rect: r})
		f.fills[layerBorder] = append(f.fills[layerBorder], Fill{Rect: r, Color: "000000"})
	}
}

// closePage finishes the current page.
func (f *flow) closePage() {
	p := f.page
	if p == nil || f.failed || f.closed == p {
		return
	}
	f.closed = p
	f.endRegion()
	var down Length
	switch f.sec.setup.VerticalAlign {
	case "both":
		f.b.note("layout.valign-both")
	case "center":
		down = max(0, (f.bottom-f.regionMax)/2)
	case "bottom":
		down = max(0, f.bottom-f.regionMax)
	}
	if down > 0 {
		for _, l := range p.Body {
			l.move(0, down)
		}
		for _, t := range p.Tables {
			moveTable(t, down)
		}
		for i := range p.Decorations {
			d := &p.Decorations[i]
			d.Y += down
			if d.Line != nil {
				d.Line.move(0, down)
			}
		}
		for _, l := range f.fills {
			for i := range l {
				l[i].Y += down
			}
		}
	}
	for _, l := range f.fills {
		p.Fills = append(p.Fills, l...)
	}
	f.fills = [layers][]Fill{}
	if !p.Blank {
		f.pageBorders(p)
	}
}

// moveTable moves a table down the page; nesting is bounded by maxTableDepth.
func moveTable(t *Table, dy Length) {
	t.Y += dy
	for _, r := range t.Rows {
		r.Y += dy
		for _, c := range r.Cells {
			c.Y += dy
			for _, l := range c.Lines {
				l.move(0, dy)
			}
			for _, inner := range c.Tables {
				moveTable(inner, dy)
			}
		}
	}
}

// newPage moves on to the next page of the section; forced says a break asked
// for it.
func (f *flow) newPage(forced bool) {
	if f.probe {
		f.failed = true
	}
	if f.stopped() {
		return
	}
	next := f.printedNo + 1
	f.closePage()
	f.startPage(next, false, false)
	f.keep = forced
}

func (f *flow) newColumn(forced bool) {
	if f.col+1 < len(f.sec.cols) {
		f.regionMax = max(f.regionMax, f.y)
		f.col++
		f.y, f.atTop, f.keep = f.regionTop, true, forced
		return
	}
	f.newPage(forced)
}

// balanced fills the columns of a section that another follows on the same
// page to the least height that holds it.
func (f *flow) balanced(blocks []block) {
	fits := func(h Length) bool {
		trial := *f
		trial.probe, trial.page, trial.fills = true, &Page{Content: f.page.Content}, [layers][]Fill{}
		trial.bottom = f.regionTop + h
		trial.place(blocks)
		return !trial.failed
	}
	lo, hi := Length(0), f.bottom-f.regionTop
	if !fits(hi) {
		f.place(blocks)
		return
	}
	for hi-lo > twip {
		if mid := lo + (hi-lo)/2; fits(mid) {
			hi = mid
		} else {
			lo = mid
		}
	}
	bottom := f.bottom
	f.bottom = f.regionTop + hi
	page := f.page
	f.place(blocks)
	if f.page == page {
		f.bottom = bottom
	}
}

func (f *flow) place(blocks []block) {
	for i, bl := range blocks {
		if f.stopped() {
			return
		}
		if err := f.b.ctx.Err(); err != nil {
			f.err = err
			return
		}
		switch b := bl.(type) {
		case *paraBlock:
			f.paragraph(blocks, i, b)
		case *tableBlock:
			f.table(b)
		}
	}
}

func (f *flow) gap(p *paraBlock) Length {
	if !f.atTop {
		return f.prev.gap(p)
	}
	if f.keep {
		return p.before
	}
	return 0
}

// canMove reports whether a new column would give more room than is left.
func (f *flow) canMove() bool { return f.y > f.page.Content.Y || f.probe }

func (f *flow) width() Length { return f.sec.cols[f.col].Width }

// maxChain bounds the paragraphs kept with the next.
const maxChain = 100

// chain is the height that the paragraphs kept together from blocks[0] need,
// with the start of what follows them.
func (f *flow) chain(blocks []block, width Length) Length {
	var h Length
	var prev spacing
	for i, bl := range blocks[:min(len(blocks), maxChain)] {
		if h > f.bottom-f.regionTop {
			break
		}
		switch b := bl.(type) {
		case *paraBlock:
			if i > 0 {
				h += prev.gap(b)
			}
			lines, _ := paraLines(b, 0, width, f.bottom-f.regionTop)
			if !b.keepNext {
				// Only what must share the page with the chain.
				n := 1
				switch {
				case b.keepLines || b.widow && len(lines) <= 3:
					n = len(lines)
				case b.widow:
					n = 2
				}
				return h + lines[n-1].y + lines[n-1].h
			}
			h += lines[len(lines)-1].y + lines[len(lines)-1].h
			prev = spacingOf(b)
		case *tableBlock:
			if t := b.layout(width); len(t.rows) > 0 {
				h += prev.after + t.rows[0].height
			}
			return h
		}
	}
	return h
}

func (f *flow) paragraph(blocks []block, i int, p *paraBlock) {
	if p.pageBreakBefore && (!f.atTop || f.col > 0 || f.y > f.page.Content.Y) {
		f.newPage(true)
	}
	if f.stopped() {
		return
	}
	// Keeping with the next is decided at the first paragraph of a chain.
	if p.keepNext && !f.atTop {
		head := i == 0
		if !head {
			q, ok := blocks[i-1].(*paraBlock)
			head = !ok || !q.keepNext
		}
		if head {
			need := f.chain(blocks[i:], f.width())
			if f.y+f.gap(p)+need > f.bottom && need <= f.bottom-f.page.Content.Y {
				f.newColumn(false)
			}
		}
	}

	at, done := 0, false
	for !done && !f.stopped() {
		frags, all := paraLines(p, at, f.width(), f.bottom-f.y)
		gap := Length(0)
		if at == 0 || f.atTop {
			gap = f.gap(p)
		}
		if at > 0 && f.atTop {
			gap = 0
		}
		y := f.y + gap
		k, forced := 0, false
		for k < len(frags) && !forced && y+frags[k].y+frags[k].h-frags[0].y <= f.bottom {
			brk := frags[k].line.Break
			forced = brk == PageBreak || brk == ColumnBreak
			k++
		}
		if (k < len(frags) || !all) && !forced {
			fit := k
			switch {
			case p.keepLines && at == 0 && f.canMove():
				k = 0
			case p.widow:
				// Two lines at least on either side of the break (ECMA-376
				// Part 1, 17.3.1.44).
				if len(frags)-k < 2 {
					k = len(frags) - 2
				}
				if at == 0 && k < 2 {
					k = 0
				}
			}
			if k <= 0 {
				if f.canMove() {
					f.newColumn(false)
					continue
				}
				// Nothing gives more room: place what fits, or one line.
				k = max(1, fit)
			}
		}
		f.lines(p, frags[:k], y)
		f.prev = spacingOf(p)
		last := frags[k-1].line
		done = all && k == len(frags) && !forced
		if !done {
			at = last.Next
			switch {
			case forced && last.Break == PageBreak:
				f.newPage(true)
			case forced:
				f.newColumn(true)
			default:
				f.newColumn(false)
			}
		}
	}
	if !f.probe {
		p.cached = nil
	}
}

// lines puts lines of a paragraph in the current column from y.
func (f *flow) lines(p *paraBlock, frags []frag, y Length) {
	base := frags[0].y
	x := f.left + f.sec.cols[f.col].X
	from := len(f.page.Body)
	var tables []*Table
	for i := range frags {
		fr := frags[i]
		fr.y -= base
		emit([]frag{fr}, x, y, sink{lines: &f.page.Body, tables: &tables, fills: &f.fills})
		f.y = y + fr.y + fr.h
	}
	f.atTop = false
	for _, l := range f.page.Body[from:] {
		l.Column = f.col
		if f.sec.countBy > 0 && p.numbered && !f.probe {
			f.lineNumber(p, l, x)
		}
	}
}

func (f *flow) lineNumber(p *paraBlock, l *Line, x Length) {
	f.lineNo++
	if f.lineNo%f.sec.countBy != 0 {
		return
	}
	l.Number = f.lineNo
	s, err := f.b.shape(Paragraph{Mark: p.mark, Spans: []Span{{Text: strconv.Itoa(f.lineNo), Style: p.mark}}})
	if err != nil {
		f.err = err
		return
	}
	n := s.Line(0, 1<<40)
	n.move(x-f.sec.distance-n.Right, l.Baseline-n.Baseline)
	f.page.Decorations = append(f.page.Decorations, Decoration{Kind: LineNumber, Rect: Rect{n.X, n.Top, n.Right - n.X, n.Height}, Line: &n})
}

func (f *flow) table(tb *tableBlock) {
	if f.stopped() {
		return
	}
	if !f.atTop {
		f.y += f.prev.after
	}
	t := tb.layout(f.width())
	headers := 0
	var headerH Length
	for headers < len(t.rows) && t.rows[headers].header {
		headerH += t.rows[headers].height
		headers++
	}
	var out *Table
	var outPage *Page
	outCol := 0
	put := func(r *rowLayout, repeated bool) {
		x := f.left + f.sec.cols[f.col].X
		if out == nil || outPage != f.page || outCol != f.col {
			out, outPage, outCol = t.newTable(x, f.y), f.page, f.col
			f.page.Tables = append(f.page.Tables, out)
		}
		from := len(out.Rows)
		t.emitRow(out, r, x, f.y, r.height, repeated, sink{fills: &f.fills})
		for _, c := range out.Rows[from].Cells {
			for _, l := range c.Lines {
				l.Column = f.col
			}
		}
		f.y += r.height
		f.atTop = false
	}
	// next moves to a new column and repeats the header rows there.
	fresh := Length(-1)
	next := func(r int) {
		f.newColumn(false)
		if f.stopped() {
			return
		}
		if r >= headers && headerH <= (f.bottom-f.regionTop)/2 {
			for _, h := range t.rows[:headers] {
				put(h, true)
			}
		}
		fresh = f.y
	}
	// canMove is false just after a new column: it would give no more room.
	canMove := func() bool { return f.y != fresh && f.canMove() }

	for r := 0; r < len(t.rows) && !f.stopped(); {
		row := t.rows[r]
		end := min(len(t.rows), r+max(1, row.span))
		var h Length
		for _, x := range t.rows[r:end] {
			h += x.height
		}
		tall := h > f.bottom-f.page.Content.Y
		if f.y+h <= f.bottom {
			for _, x := range t.rows[r:end] {
				put(x, false)
			}
			r = end
			continue
		}
		if end-r == 1 && (!row.cantSplit && !row.exact || tall) {
			if head, rest, ok := t.split(row, f.bottom-f.y); ok {
				put(head, false)
				next(r)
				// The rest takes the row's place.
				cp := *t
				cp.rows = slices.Clone(t.rows)
				cp.rows[r] = rest
				t = &cp
				continue
			}
		}
		if canMove() {
			next(r)
			continue
		}
		// Nothing gives more room.
		put(row, false)
		r++
	}
	f.prev = spacing{}
}

// pageBorders draws the borders of a page (ECMA-376 Part 1, 17.6.10).
func (f *flow) pageBorders(p *Page) {
	node := f.sec.borders
	if node.IsZero() || f.probe {
		return
	}
	space := node.NamespaceURI()
	attr := func(n markup.Node, local string) string {
		v, _ := n.Attr(space, local)
		return v
	}
	first := p.Number == 1 || f.res.Pages[p.Number-2].Section != p.Section
	if d := attr(node, "display"); d == "firstPage" && !first || d == "notFirstPage" && first {
		return
	}
	fromPage := attr(node, "offsetFrom") == "page"
	type side struct {
		w, gap Length
		color  string
	}
	var sides [4]side
	for i, name := range [...]string{"top", "left", "bottom", "right"} {
		n := node.Child(space, name)
		if n.IsZero() {
			continue
		}
		if v := attr(n, "val"); v == "nil" || v == "none" {
			continue
		} else if borderNumbers[v] == 0 {
			f.b.note("layout.page-border-art")
		}
		sz, _ := strconv.Atoi(attr(n, "sz"))
		gap, _ := strconv.Atoi(attr(n, "space"))
		color := attr(n, "color")
		if len(color) != 6 {
			color = "000000"
		}
		sides[i] = side{Length(max(0, min(sz, 96))) * eighth, Length(max(0, min(gap, 31))) * Point, color}
	}
	top, left, bottom, right := sides[0], sides[1], sides[2], sides[3]
	// The outer edges of the four borders.
	x0, y0, x1, y1 := left.gap, top.gap, p.Width-right.gap, p.Height-bottom.gap
	if !fromPage {
		c := p.Content
		x0, y0 = c.X-left.gap-left.w, c.Y-top.gap-top.w
		x1, y1 = c.X+c.Width+right.gap+right.w, c.Y+c.Height+bottom.gap+bottom.w
	}
	for i, r := range [...]Rect{
		{x0, y0, x1 - x0, top.w}, {x0, y0, left.w, y1 - y0},
		{x0, y1 - bottom.w, x1 - x0, bottom.w}, {x1 - right.w, y0, right.w, y1 - y0},
	} {
		if s := sides[i]; s.w > 0 {
			p.Decorations = append(p.Decorations, Decoration{Kind: PageBorder, Rect: r})
			p.Fills = append(p.Fills, Fill{Rect: r, Color: s.color})
		}
	}
}
