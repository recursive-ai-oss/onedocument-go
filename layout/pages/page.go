package pages

import (
	"cmp"
	"recursiveai.org/go/onedocument/internal/pagesink"
	"recursiveai.org/go/onedocument/layout"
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

	width, height, left, right layout.Length
	// cols are the columns, x from the left margin.
	cols  []Column
	textW layout.Length
	pitch layout.Length

	// Line numbering (ECMA-376 Part 1, 17.6.8).
	countBy, skip int
	restart       string
	distance      layout.Length
	borders       markup.Node
	footnotes     document.NoteNumbering
}

func clampTwips(t document.Twips, lo, hi int) layout.Length {
	return layout.Length(max(lo, min(int(t), hi))) * twip
}

// maxPage is the largest page side, 22 inches being the largest Word offers.
const maxPage = 1 << 20

func newSection(s *document.Section) *section {
	p := s.Setup()
	sec := &section{s: s, index: s.Index(), setup: p,
		width: clampTwips(p.Width, 144, maxPage), height: clampTwips(p.Height, 144, maxPage),
		left: clampTwips(p.Margins.Left, -maxPage, maxPage), right: clampTwips(p.Margins.Right, -maxPage, maxPage),
	}
	sec.textW = max(layout.Point, sec.width-sec.left-sec.right-clampTwips(p.Margins.Gutter, 0, maxPage))
	switch p.GridType {
	case "lines", "linesAndChars", "snapToChars":
		sec.pitch = clampTwips(p.LinePitch, 0, maxPage)
	}
	if len(p.Unequal) > 0 {
		var x layout.Length
		for _, c := range p.Unequal[:min(len(p.Unequal), 45)] {
			w := clampTwips(c.Width, 0, maxPage)
			sec.cols = append(sec.cols, Column{x, max(layout.Point, w)})
			x += w + clampTwips(c.Space, 0, maxPage)
		}
	} else {
		n := layout.Length(max(1, min(p.Columns, 45)))
		space := clampTwips(p.ColumnSpace, 0, maxPage)
		w := max(layout.Point, (sec.textW-space*(n-1))/n)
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
		sec.distance = layout.Length(number(ln, "distance", 360)) * twip
	}
	sec.borders = node.Child(space, "pgBorders")
	sec.footnotes = s.FootnoteNumbering()
	return sec
}

// story is a header or footer laid out.
type story struct {
	frags  []frag
	height layout.Length
}

type storyKey struct {
	node  markup.Node
	width layout.Length
}

func (b *builder) story(s *document.Story, width layout.Length) (*story, error) {
	key := storyKey{s.Node(), width}
	if st := b.stories[key]; st != nil {
		return st, nil
	}
	var content []document.Block
	for bl := range s.Blocks() {
		content = append(content, bl)
	}
	fields, dynamic := b.fields, b.dynamic
	b.fields, b.dynamic, b.simple = nil, false, markup.Node{}
	blocks, err := b.blocks(content, 0, 0)
	b.fields = fields
	varies := b.dynamic
	b.dynamic = dynamic
	if err != nil {
		return nil, err
	}
	st := &story{}
	st.frags, st.height = stack(blocks, width)
	// A story that says something else from page to page is read again for
	// each.
	if !varies {
		b.stories[key] = st
	}
	return st, nil
}

// flow puts blocks on pages.
type flow struct {
	b *builder
	// sink takes finished pages. A first pass that meets a value that depends
	// on where things land keeps of each page only what m notes: gather.
	sink     *pagesink.Layout
	pass     int
	gather   bool
	m        *pageMap
	res      *Result
	maxPages int
	// probe is a trial on a page that is thrown away, to see whether the
	// content fits; failed says that it does not.
	probe, failed, full bool
	err                 error

	page *Page
	// fills are those of the body of the page.
	fills [layers][]layout.Fill
	sec   *section
	// left is the left margin of the page, and first whether it is the first of
	// its section.
	left      layout.Length
	printedNo int
	closed    *Page

	// The region of the columns being filled: it starts below any section
	// above it on the page.
	y, regionTop, bottom, regionMax layout.Length
	col                             int

	prev spacing
	// atTop is set where nothing is above in the column, and keep where space
	// before a paragraph stays there.
	atTop, keep bool
	lineNo      int

	// excl are the places of the page that text keeps out of, and area the
	// notes of the column.
	excl []exclusion
	area noteArea
	// bodyFloats is where the objects of the body start among those of the
	// page, after those of the header and footer.
	bodyFloats int
	// emptyY is where an empty column starts below a continuation separator.
	emptyY layout.Length
	// The page margins, which objects are placed from.
	marginTop, marginBottom layout.Length
}

func (f *flow) stopped() bool { return f.failed || f.full || f.err != nil }

func (f *flow) run() error {
	a := f.b.a
	for i, content := range a.parts {
		sec := newSection(a.sections[i])
		f.b.section = i
		blocks, err := f.b.blocks(content, sec.pitch, 0)
		if err != nil {
			return err
		}
		ends, err := f.b.endnotes(i)
		if err != nil {
			return err
		}
		blocks = append(blocks, ends...)
		f.startSection(sec)
		if !f.stopped() && i+1 < len(a.parts) && len(sec.cols) > 1 && a.sections[i+1].Setup().Type == document.Continuous {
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
	// What is left of long notes gets pages of its own.
	for len(f.area.carried) > 0 && !f.stopped() {
		f.newPage(false)
	}
	f.closePage()
	if n := len(f.res.Pages); n > 0 && f.err == nil {
		f.give(f.res.Pages[n-1])
	}
	return cmp.Or(f.err, f.b.failed)
}

// give notes what a finished page says, hands it to the sink and empties it.
// The pages of a first pass that has used a fact are wrong, or cannot be known
// to be right before the pass ends, so they are not handed out; those of a
// later pass are, and are taken back if the pass turns out not to be the last.
func (f *flow) give(p *Page) {
	if f.sink == nil || f.probe || f.err != nil {
		return
	}
	f.m.add(p.Number-1, p)
	if f.pass == 1 && !f.gather && len(f.b.used) > 0 {
		f.gather = true
		f.sink.Reset()
	}
	if !f.gather {
		f.sink.Page(p, f.b.inlineText)
	}
	*p = Page{Number: p.Number, Printed: p.Printed, Blank: p.Blank, Section: p.Section,
		Width: p.Width, Height: p.Height, Content: p.Content, printed: p.printed}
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
				if len(old.cols) > 1 || len(sec.cols) > 1 {
					// The notes so far stay where they are, above which the
					// new columns end.
					h := f.area.height
					f.flushNotes()
					f.bottom -= h
				}
				f.sec, f.col = sec, 0
				f.y = max(f.y, f.regionMax)
				f.regionTop, f.regionMax = f.y, f.y
				f.left = f.marginLeft(sec, f.page.Number)
				f.startRegion()
				f.restartLines("newSection")
				return
			}
		case document.NextColumn:
			if same && len(old.cols) == len(sec.cols) && f.col+1 < len(sec.cols) {
				f.regionMax = max(f.regionMax, f.y)
				f.flushNotes()
				f.sec = sec
				f.col++
				f.y, f.atTop, f.keep = f.regionTop, true, true
				f.startNotes()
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
			f.b.note("layout.blank-page")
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

func (f *flow) marginLeft(sec *section, printed int) layout.Length {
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
		Width: sec.width, Height: sec.height, Section: sec.index, printed: printed}
	f.page, f.printedNo = p, printed
	f.res.Pages = append(f.res.Pages, p)
	if n := len(f.res.Pages); n > 1 {
		f.give(f.res.Pages[n-2])
	}
	f.left = f.marginLeft(sec, printed)

	m := sec.setup.Margins
	top, bottom := clampTwips(m.Top, -maxPage, maxPage), clampTwips(m.Bottom, -maxPage, maxPage)
	if f.b.settings.GutterAtTop {
		top += clampTwips(m.Gutter, 0, maxPage)
	}
	// A negative margin keeps the body where it says, whatever the header
	// needs (ECMA-376 Part 1, 17.6.11).
	bodyTop, bodyBottom := max(top, -top), sec.height-max(bottom, -bottom)
	f.excl, f.col, f.bodyFloats, f.emptyY = nil, 0, 0, 0
	f.marginTop, f.marginBottom = bodyTop, bodyBottom
	var under [layers][]layout.Fill
	typ := sec.s.PageType(first, printed)
	f.b.header = &headerContext{printed: printed, text: p.Printed, section: sec.index, page: len(f.res.Pages) - 1}
	into := func(lines *[]*layout.Line, tables *[]*Table) sink {
		return sink{lines: lines, tables: tables, fills: &under, colWidth: sec.textW,
			place: func(a *anchor, x, top, width layout.Length) {
				r := f.region()
				r.colX, r.colW, r.paraTop, r.lineTop, r.charX = x, width, top, top, x
				f.float(a, r, false)
			}}
	}
	if h, ok := sec.s.Header(typ); ok {
		if st := f.story(h, sec.textW); st != nil {
			y := clampTwips(m.Header, 0, maxPage)
			emit(st.frags, f.left, y, into(&p.Header, &p.HeaderTables))
			if top >= 0 {
				bodyTop = max(bodyTop, y+st.height)
			}
		}
	}
	if h, ok := sec.s.Footer(typ); ok {
		if st := f.story(h, sec.textW); st != nil {
			y := sec.height - clampTwips(m.Footer, 0, maxPage) - st.height
			emit(st.frags, f.left, y, into(&p.Footer, &p.FooterTables))
			if bottom >= 0 {
				bodyBottom = min(bodyBottom, y)
			}
		}
	}
	f.b.header = nil
	f.bodyFloats = len(p.Floats)
	for _, l := range under {
		p.Fills = append(p.Fills, l...)
	}
	bodyBottom = max(bodyBottom, bodyTop)
	p.Content = layout.Rect{X: f.left, Y: bodyTop, Width: sec.textW, Height: bodyBottom - bodyTop}
	p.Columns = f.columns(sec)
	p.Regions = []Region{{Top: bodyTop, Bottom: bodyBottom, Columns: p.Columns}}
	f.fills = [layers][]layout.Fill{}
	f.y, f.regionTop, f.regionMax, f.bottom = bodyTop, bodyTop, bodyTop, bodyBottom
	f.col, f.atTop = 0, true
	if sec.restart == "" || sec.restart == "newPage" {
		f.lineNo = sec.skip
	}
	f.startNotes()
}

func (f *flow) story(s *document.Story, width layout.Length) *story {
	st, err := f.b.story(s, width)
	if err != nil {
		f.err = err
	}
	return st
}

// columns are those of a section on the current page.
func (f *flow) columns(sec *section) []Column {
	var out []Column
	for _, c := range sec.cols {
		out = append(out, Column{f.left + c.X, c.Width})
	}
	return out
}

// startRegion notes that the columns of the current section begin at f.y.
func (f *flow) startRegion() {
	n := len(f.page.Regions)
	if n == 0 {
		return
	}
	last, cols := &f.page.Regions[n-1], f.columns(f.sec)
	switch {
	case slices.Equal(last.Columns, cols):
	case last.Top == f.y:
		last.Columns = cols
	default:
		bottom := last.Bottom
		last.Bottom = f.y
		f.page.Regions = append(f.page.Regions, Region{Top: f.y, Bottom: bottom, Columns: cols})
	}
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
		r := layout.Rect{X: x - layout.Point/4, Y: f.regionTop, Width: layout.Point / 2, Height: f.regionMax - f.regionTop}
		f.page.Decorations = append(f.page.Decorations, Decoration{Kind: ColumnSeparator, Rect: r})
		f.fills[layerBorder] = append(f.fills[layerBorder], layout.Fill{Rect: r, Color: "000000"})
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
	var down layout.Length
	switch f.sec.setup.VerticalAlign {
	case "both":
		f.b.note("layout.valign-both")
	case "center":
		down = max(0, (f.bottom-f.area.height-f.regionMax)/2)
	case "bottom":
		down = max(0, f.bottom-f.area.height-f.regionMax)
	}
	if down > 0 {
		for _, l := range p.Body {
			l.Shift(0, down)
		}
		for _, l := range p.Endnotes {
			l.Shift(0, down)
		}
		for _, t := range p.Tables {
			moveTable(t, down)
		}
		for i := 1; i < len(p.Regions); i++ {
			p.Regions[i-1].Bottom += down
			p.Regions[i].Top += down
		}
		for _, o := range p.Floats {
			if o.inText {
				o.move(down)
			}
		}
		for i := range p.Decorations {
			d := &p.Decorations[i]
			if d.Kind == Watermark {
				continue
			}
			d.Y += down
			if d.Line != nil {
				d.Line.Shift(0, down)
			}
		}
		for _, l := range f.fills {
			for i := range l {
				l[i].Y += down
			}
		}
	}
	f.y += down
	f.flushNotes()
	for _, l := range f.fills {
		p.Fills = append(p.Fills, l...)
	}
	f.fills = [layers][]layout.Fill{}
	if !p.Blank {
		f.pageBorders(p)
	}
}

// moveTable moves a table down the page; nesting is bounded by maxTableDepth.
func moveTable(t *Table, dy layout.Length) {
	t.Y += dy
	for _, r := range t.Rows {
		r.Y += dy
		for _, c := range r.Cells {
			c.Y += dy
			for _, l := range c.Lines {
				l.Shift(0, dy)
			}
			for _, inner := range c.Tables {
				moveTable(inner, dy)
			}
		}
	}
}

func (o *Float) move(dy layout.Length) {
	o.Y += dy
	if o.Turn.Angle != 0 {
		o.Turn.Y += dy
	}
	for _, l := range o.Lines {
		l.Shift(0, dy)
	}
	for _, t := range o.Tables {
		moveTable(t, dy)
	}
	for i := range o.Fills {
		o.Fills[i].Y += dy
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
		f.flushNotes()
		f.col++
		f.y, f.atTop, f.keep, f.emptyY = f.regionTop, true, forced, 0
		f.startNotes()
		return
	}
	f.newPage(forced)
}

// balanced fills the columns of a section that another follows on the same
// page to the least height that holds it.
func (f *flow) balanced(blocks []block) {
	fits := func(h layout.Length) bool {
		trial := *f
		trial.probe, trial.page, trial.fills = true, &Page{Content: f.page.Content, Width: f.page.Width, Height: f.page.Height}, [layers][]layout.Fill{}
		trial.excl = slices.Clip(f.excl)
		trial.bottom = f.regionTop + h
		trial.place(blocks)
		return !trial.failed
	}
	lo, hi := layout.Length(0), f.bottom-f.regionTop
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
	for i := 0; i < len(blocks); i++ {
		if f.stopped() {
			return
		}
		if err := f.b.ctx.Err(); err != nil {
			f.err = err
			return
		}
		switch b := blocks[i].(type) {
		case *paraBlock:
			if b.frame == nil {
				f.paragraph(blocks, i, b)
				continue
			}
			// Paragraphs with one set of frame properties share the frame.
			framed := []*paraBlock{b}
			for i+1 < len(blocks) {
				next, ok := blocks[i+1].(*paraBlock)
				if !ok || next.frame == nil || *next.frame != *b.frame {
					break
				}
				framed = append(framed, next)
				i++
			}
			f.frame(framed)
			if !f.probe {
				for _, p := range framed {
					p.release()
				}
			}
		case *tableBlock:
			if b.float != nil {
				f.floatTable(b)
			} else {
				f.table(b)
			}
			// A placed table is not looked at again.
			if !f.probe {
				blocks[i] = nil
			}
		}
	}
}

func (f *flow) gap(p *paraBlock) layout.Length {
	if !f.atTop {
		return f.prev.gap(p)
	}
	if f.keep {
		return p.before
	}
	return 0
}

// canMove reports whether a new column would give more room than is left.
func (f *flow) canMove() bool {
	return f.y > f.page.Content.Y && f.y != f.emptyY || f.area.height > 0 || f.probe
}

func (f *flow) width() layout.Length { return f.sec.cols[f.col].Width }

// maxChain bounds the paragraphs kept with the next.
const maxChain = 100

// chain is the height that the paragraphs kept together from blocks[0] need,
// with the start of what follows them.
func (f *flow) chain(blocks []block, width layout.Length) layout.Length {
	var h layout.Length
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
				h += prev.after + t.row(0).height
			}
			return h
		}
	}
	return h
}

func (f *flow) paragraph(blocks []block, i int, p *paraBlock) {
	if p.pageBreakBefore && (!f.atTop || f.col > 0 || f.y > f.page.Content.Y) {
		// Word 2013 and later drop the space before there.
		f.newPage(true)
		f.keep = f.b.settings.CompatibilityMode < 15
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
			// As in Word, a chain that no column holds starts a new one too.
			if f.y+f.gap(p)+need > f.bottom {
				f.newColumn(false)
			}
		}
	}

	at, done := 0, false
	// The objects of the paragraph that are not yet placed.
	pending := p.anchors
	for !done && !f.stopped() {
		if p.endnote && p.separator == 0 && f.atTop && f.y != f.emptyY && !f.probe {
			f.continueEndnotes()
		}
		gap := layout.Length(0)
		if at == 0 || f.atTop {
			gap = f.gap(p)
		}
		if at > 0 && f.atTop {
			gap = 0
		}
		y := f.y + gap
		mark := f.floatMark()
		f.floatAll(pending, y, nil)
		frags, all := f.cut(p, at, y)
		if slices.ContainsFunc(pending, (*anchor).needsLines) {
			f.takeBack(mark)
			f.floatAll(pending, y, frags)
			frags, all = f.cut(p, at, y)
		}
		// areas holds the notes as they are with each line added.
		area := f.area
		var areas []noteArea
		k, forced := 0, false
		for k < len(frags) && !forced {
			bottom := y + frags[k].y + frags[k].h
			if bottom > f.bottom {
				break
			}
			next, ok := f.reserve(area, frags[k].notes, f.bottom-bottom, false)
			if !ok {
				break
			}
			area = next
			areas = append(areas, area)
			brk := frags[k].line.Break
			forced = brk == layout.PageBreak || brk == layout.ColumnBreak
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
					f.takeBack(mark)
					f.newColumn(false)
					continue
				}
				// Nothing gives more room: place what fits, or one line.
				k = max(1, fit)
			}
		}
		if n := min(k, len(areas)); n > 0 {
			f.area = areas[n-1]
		}
		for _, fr := range frags[min(k, len(areas)):k] {
			f.area, _ = f.reserve(f.area, fr.notes, f.bottom-y-fr.y-fr.h, true)
		}
		last := frags[k-1].line
		// A page break that ends the paragraph keeps the paragraph mark: nothing
		// of the paragraph follows on the new page.
		if forced && last.Break == layout.PageBreak && all && k == len(frags)-1 && len(frags[k].line.Runs) == 0 &&
			!f.b.settings.SplitPageBreak && len(pending) == 0 {
			f.lines(p, frags[:k], y)
			f.prev = spacingOf(p)
			f.newPage(true)
			// The next paragraph starts the page without its space before.
			f.keep = false
			break
		}
		done = all && k == len(frags) && !forced
		if !done && len(pending) > 0 {
			// Objects anchored further on go with their lines.
			end := lineEnd(frags[k-1])
			var here, later []*anchor
			for _, a := range pending {
				if a.pos < end {
					here = append(here, a)
				} else {
					later = append(later, a)
				}
			}
			f.takeBack(mark)
			f.floatAll(here, y, frags[:k])
			pending = later
		}
		f.lines(p, frags[:k], y)
		f.prev = spacingOf(p)
		if !done {
			at = last.Next
			switch {
			case forced && last.Break == layout.PageBreak:
				// Before Word 2013, the text after a break that opens its
				// paragraph has the space before again.
				leading := frags[0].line.First && k == 1 && len(last.Runs) == 0
				f.newPage(true)
				if leading && f.b.settings.CompatibilityMode < 15 {
					f.y += p.before
				}
			case forced:
				f.newColumn(true)
			default:
				f.newColumn(false)
			}
		}
	}
	if !f.probe {
		p.release()
	}
}

// cut breaks a paragraph from a position on for the column, around what text
// keeps out of when its first line would start at y.
func (f *flow) cut(p *paraBlock, at int, y layout.Length) ([]frag, bool) {
	if len(f.excl) == 0 {
		return paraLines(p, at, f.width(), f.bottom-y)
	}
	return around(p, f.excl, at, f.left+f.sec.cols[f.col].X, f.width(), y, f.bottom-y)
}

// lines puts lines of a paragraph in the current column from y.
func (f *flow) lines(p *paraBlock, frags []frag, y layout.Length) {
	x := f.left + f.sec.cols[f.col].X
	dest := &f.page.Body
	if p.endnote {
		dest = &f.page.Endnotes
	}
	from := len(*dest)
	var tables []*Table
	for i := range frags {
		emit(frags[i:i+1], x, y, sink{lines: dest, tables: &tables, fills: &f.fills,
			decorations: &f.page.Decorations, colWidth: f.width()})
		f.y = y + frags[i].y + frags[i].h
	}
	f.atTop = false
	for _, l := range (*dest)[from:] {
		l.Column = f.col
		if f.sec.countBy > 0 && p.numbered && !f.probe && !p.endnote {
			f.lineNumber(p, l, x)
		}
	}
}

func (f *flow) lineNumber(p *paraBlock, l *layout.Line, x layout.Length) {
	f.lineNo++
	if f.lineNo%f.sec.countBy != 0 {
		return
	}
	l.Number = f.lineNo
	s, err := f.b.shape(layout.Paragraph{Mark: p.mark, Spans: []layout.Span{{Text: strconv.Itoa(f.lineNo), Style: p.mark}}})
	if err != nil {
		f.err = err
		return
	}
	n := s.Line(0, 1<<40)
	n.Shift(x-f.sec.distance-n.Right, l.Baseline-n.Baseline)
	f.page.Decorations = append(f.page.Decorations, Decoration{Kind: LineNumber, Rect: layout.Rect{X: n.X, Y: n.Top, Width: n.Right - n.X, Height: n.Height}, Line: &n})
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
	var headerH layout.Length
	for headers < len(t.rows) && tb.rows[headers].header {
		headerH += t.row(headers).height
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
		t.emitRow(out, r, x, f.y, r.height, repeated, sink{fills: &f.fills, place: f.placeInCell})
		for _, c := range out.Rows[from].Cells {
			for _, l := range c.Lines {
				l.Column = f.col
			}
		}
		// The row is on the page; only a header row is put again.
		if !f.probe && !r.header {
			for _, c := range r.cells {
				c.frags = nil
			}
		}
		f.y += r.height
		f.atTop = false
	}
	// next moves to a new column and repeats the header rows there.
	fresh := layout.Length(-1)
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
		row := t.row(r)
		end := min(len(t.rows), r+max(1, row.span))
		var h layout.Length
		for _, x := range t.rows[r:end] {
			h += x.height
		}
		tall := h > f.bottom-f.page.Content.Y
		// A row that a floating object is in the way of goes below it.
		x := f.left + f.sec.cols[f.col].X + t.x
		if edge, ok := under(f.excl, x, x+t.width, f.y, f.y+h); ok && edge+h <= f.bottom {
			f.y, out = edge, nil
			continue
		}
		var refs []noteRef
		for _, x := range t.rows[r:end] {
			refs = append(refs, rowNotes(x)...)
		}
		if area, ok := f.reserve(f.area, refs, f.bottom-f.y-h, false); ok && f.y+h <= f.bottom {
			f.area = area
			for _, x := range t.rows[r:end] {
				put(x, false)
			}
			r = end
			continue
		}
		if end-r == 1 && (!row.cantSplit && !row.exact || tall) {
			if head, rest, ok := t.split(row, f.bottom-f.y-f.area.height); ok {
				f.area, _ = f.reserve(f.area, rowNotes(head), f.bottom-f.y-head.height, true)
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
		f.area, _ = f.reserve(f.area, rowNotes(row), f.bottom-f.y-row.height, true)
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
		w, gap layout.Length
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
		sides[i] = side{layout.Length(max(0, min(sz, 96))) * eighth, layout.Length(max(0, min(gap, 31))) * layout.Point, color}
	}
	top, left, bottom, right := sides[0], sides[1], sides[2], sides[3]
	// The outer edges of the four borders.
	x0, y0, x1, y1 := left.gap, top.gap, p.Width-right.gap, p.Height-bottom.gap
	if !fromPage {
		c := p.Content
		x0, y0 = c.X-left.gap-left.w, c.Y-top.gap-top.w
		x1, y1 = c.X+c.Width+right.gap+right.w, c.Y+c.Height+bottom.gap+bottom.w
	}
	for i, r := range [...]layout.Rect{
		{X: x0, Y: y0, Width: x1 - x0, Height: top.w}, {X: x0, Y: y0, Width: left.w, Height: y1 - y0},
		{X: x0, Y: y1 - bottom.w, Width: x1 - x0, Height: bottom.w}, {X: x1 - right.w, Y: y0, Width: right.w, Height: y1 - y0},
	} {
		if s := sides[i]; s.w > 0 {
			p.Decorations = append(p.Decorations, Decoration{Kind: PageBorder, Rect: r})
			p.Fills = append(p.Fills, layout.Fill{Rect: r, Color: s.color})
		}
	}
}
