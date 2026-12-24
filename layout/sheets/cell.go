package sheets

import (
	"context"
	"math"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

type builder struct {
	ctx    context.Context
	config config
	w      *spreadsheet.Workbook
	styles *spreadsheet.Styles
	setter textset.Setter
	notes  map[string]bool
	subs   map[string]layout.Substitution

	formats map[string]*numfmt.Format
	cells   map[int]*cellStyle
	// normal is the font of the workbook's normal style, screen how its digits
	// measure columns and space the width of its space.
	normal spreadsheet.Font
	screen screen
	space  layout.Length
	placed int
	long   int // of maxLongText, what the long cells set so far have taken
	rows   int // those of the sheets planned so far
	// blackAndWhite is that of the sheet being laid out.
	blackAndWhite bool
	errors        string // how errors print
}

// cellStyle is a cell format as layout uses it.
type cellStyle struct {
	spreadsheet.Style
	fill string // RRGGBB, "" for none
	// border tells that a side or diagonal is drawn.
	border bool
	// text is the style of text in the style's font and its own colour, as made
	// for a sheet printed in black and white when textBlack is set.
	text      *layout.Style
	textBlack bool
	// bar, icon and hideValue are those of conditional formats.
	bar       *spreadsheet.CellBar
	icon      *spreadsheet.CellIcon
	hideValue bool
}

func newBuilder(ctx context.Context, w *spreadsheet.Workbook, c config) *builder {
	b := &builder{
		ctx: ctx, config: c, w: w, styles: w.Styles(), setter: textset.NewSetter(c.fonts),
		notes: map[string]bool{}, subs: map[string]layout.Substitution{},
		formats: map[string]*numfmt.Format{}, cells: map[int]*cellStyle{},
	}
	b.normal = b.styles.Style(0).Font
	b.measureNormal()
	return b
}

func (b *builder) note(code string) { b.notes[code] = true }

func (b *builder) style(index int) *cellStyle {
	if s := b.cells[index]; s != nil {
		return s
	}
	s := b.newStyle(b.styles.Style(index))
	b.cells[index] = s
	return s
}

func (b *builder) newStyle(style spreadsheet.Style) *cellStyle {
	s := &cellStyle{Style: style}
	switch f := s.Fill; {
	case f.Gradient != nil:
		if len(f.Gradient.Stops) > 0 {
			s.fill = b.color(f.Gradient.Stops[0].Color, "FFFFFF")
		}
	case f.Pattern == "" || f.Pattern == "none":
	case f.Pattern == "solid":
		s.fill = b.color(f.Foreground, "")
	default:
		// A pattern that names no foreground has the automatic one, black: the
		// paper stands for it better than that would.
		s.fill = b.color(f.Foreground, b.color(f.Background, "FFFFFF"))
	}
	d := s.Border
	for _, l := range []spreadsheet.BorderLine{d.Left, d.Right, d.Top, d.Bottom} {
		s.border = s.border || l.Style != "" && l.Style != "none"
	}
	s.border = s.border || (d.DiagonalUp || d.DiagonalDown) && d.Diagonal.Style != "" && d.Diagonal.Style != "none"
	return s
}

const hexDigits = "0123456789ABCDEF"

func hex(v uint32) string {
	var out [6]byte
	for i := range out {
		out[i] = hexDigits[v>>(20-4*i)&15]
	}
	return string(out[:])
}

func (b *builder) color(c spreadsheet.Color, def string) string {
	if v, ok := b.styles.ResolveColor(c); ok {
		return hex(v)
	}
	return def
}

// font is the style of text in a font of the workbook; color, when not "",
// replaces that of the font.
func (b *builder) font(f spreadsheet.Font, color string) *layout.Style {
	name := f.Name
	if name == "" {
		name = "Calibri"
	}
	size := f.SizePoints
	if !(size > 0) {
		size = 11
	}
	s := &layout.Style{
		Font: name, HighFont: name, EastAsiaFont: name, ComplexFont: name,
		Size: layout.Pt(min(size, 409)), Bold: f.Bold, Italic: f.Italic, BoldComplex: f.Bold, ItalicComplex: f.Italic,
		Strike: f.Strike, Superscript: f.VertAlign == "superscript", Subscript: f.VertAlign == "subscript",
		Color: color,
	}
	if s.Color == "" {
		s.Color = b.color(f.Color, "000000")
	}
	switch f.Underline {
	case "single", "singleAccounting":
		s.Underline = "single"
	case "double", "doubleAccounting":
		s.Underline = "double"
	}
	if b.blackAndWhite {
		s.Color = "000000"
	}
	return s
}

func (b *builder) shape(p layout.Paragraph) (*layout.Shaped, error) {
	s, err := b.setter.Shape(p)
	if err != nil {
		return nil, err
	}
	b.substituted(s.Substitutions())
	return s, nil
}

func (b *builder) substituted(subs []layout.Substitution) {
	for _, sub := range subs {
		if _, ok := b.subs[sub.Requested]; !ok {
			b.subs[sub.Requested] = sub
		}
	}
}

// unbounded is wider than any cell.
const unbounded = layout.Length(1) << 45

// measure is the advance of one line of text.
func (b *builder) measure(text string, st *layout.Style) (layout.Length, error) {
	s, err := b.setter.Shape(layout.Paragraph{Spans: []layout.Span{{Text: text, Style: st}}, Mark: st})
	if err != nil {
		return 0, err
	}
	l := s.Line(0, unbounded)
	return l.Right, nil
}

func (b *builder) format(code string) *numfmt.Format {
	if code == "" {
		code = "General"
	}
	f := b.formats[code]
	if f == nil {
		var err error
		if f, err = numfmt.Parse(code); err != nil {
			f = numfmt.MustParse("General")
		}
		b.formats[code] = f
	}
	return f
}

// run is a piece of the text of a cell in one font.
type run struct {
	text  string
	style *layout.Style
}

// content is what a cell shows.
type content struct {
	runs []run
	kind spreadsheet.ValueType
	// fill is the place of the character of a *c code, which repeats to fill
	// the cell: before the run of this index.
	fill     int
	fillChar rune
}

// display formats the value of a cell for a room of the given width.
func (b *builder) display(c spreadsheet.Cell, st *cellStyle, room layout.Length) (content, error) {
	v := c.Value()
	out := content{kind: v.Type, fill: -1}
	var text string
	var res numfmt.Result
	options := numfmt.Options{DateSystem: b.w.DateSystem()}
	f := b.format(st.NumberFormat)
	switch v.Type {
	case spreadsheet.Number:
		if st.NumberFormat == "" {
			digit := layout.Length(b.screen.print) * device
			if size := st.Font.SizePoints; size > 0 && b.normal.SizePoints > 0 {
				digit = layout.Length(float64(digit) * min(size, 409) / b.normal.SizePoints)
			}
			// The room counts in digits, the minus sign of a negative number
			// among them. Excel counts them on the screen, where the padding
			// of a cell is two pixels and a gridline at 96 to the inch and
			// grows with the digit (18.3.1.13).
			fits := room + padLeft + padRight - b.screen.across(2*((b.screen.digit+3)/4)+1)
			// A few units make up for widths rounded to whole ones.
			options.MaxWidth = int(max(1, min((fits+8)/max(digit, 1), 1000)))
		}
		text, res = f.FormatNumber(v.Number, options)
	case spreadsheet.String:
		text, res = f.FormatText(v.Text, options)
	case spreadsheet.Bool:
		text = "FALSE"
		if v.Bool {
			text = "TRUE"
		}
	case spreadsheet.Error:
		text = v.Text
		switch b.errors {
		case "blank":
			text = ""
		case "dash":
			text = "--"
		case "NA":
			text = "#N/A"
		}
	default:
		return out, nil
	}
	color := ""
	if rgb, ok := res.Color.RGB(); ok {
		color = hex(rgb)
	}
	var base *layout.Style
	switch {
	case color != "":
		base = b.font(st.Font, color)
	case st.text == nil || st.textBlack != b.blackAndWhite:
		st.text, st.textBlack = b.font(st.Font, ""), b.blackAndWhite
		fallthrough
	default:
		base = st.text
	}
	if v.Type == spreadsheet.Number && res.Status != numfmt.OK {
		out.fill, out.fillChar, out.runs = 0, '#', []run{{"", base}}
		return out, nil
	}
	if v.Type == spreadsheet.String && text == v.Text {
		if rich := c.RichText(); len(rich) > 1 || len(rich) == 1 && rich[0].Font != nil {
			for _, r := range rich {
				style := base
				if r.Font != nil {
					style = b.font(*r.Font, color)
				}
				out.runs = append(out.runs, run{r.Text, style})
			}
			return out, nil
		}
	}
	// The codes _c and *c: room as wide as a character, and a character
	// repeated to the width of the cell (ECMA-376 Part 1, 18.8.31).
	at := 0
	for _, h := range res.Hints {
		if h.Pos < at || h.Pos > len(text) {
			continue
		}
		switch h.Kind {
		case numfmt.Skip:
			if h.Pos >= len(text) || text[h.Pos] != ' ' {
				continue
			}
			want, err := b.measure(string(h.Char), base)
			if err != nil {
				return out, err
			}
			space := *base
			have, err := b.measure("a a", base)
			if err != nil {
				return out, err
			}
			two, err := b.measure("aa", base)
			if err != nil {
				return out, err
			}
			space.LetterSpacing = want - (have - two)
			out.runs = append(out.runs, run{text[at:h.Pos], base}, run{" ", &space})
			at = h.Pos + 1
		case numfmt.Fill:
			out.runs = append(out.runs, run{text[at:h.Pos], base})
			out.fill, out.fillChar = len(out.runs), h.Char
			at = h.Pos
		}
	}
	out.runs = append(out.runs, run{text[at:], base})
	return out, nil
}

func (c *content) isEmpty() bool {
	for _, r := range c.runs {
		if r.text != "" {
			return false
		}
	}
	return c.fill < 0 || c.fillChar == 0
}

// spans turns runs into spans. Line feeds break lines only in wrapped text,
// and stacked text breaks after every character.
func spans(runs []run, wrap, stack bool) []layout.Span {
	// Most cells hold one run that is one span as it stands.
	if len(runs) == 1 && !stack && runs[0].text != "" && utf8.ValidString(runs[0].text) && !strings.ContainsAny(runs[0].text, "\r\n\t") {
		return []layout.Span{{Text: runs[0].text, Style: runs[0].style}}
	}
	var out []layout.Span
	n := 0
	for _, r := range runs {
		var text strings.Builder
		flush := func() {
			if text.Len() > 0 {
				out = append(out, layout.Span{Text: text.String(), Style: r.style})
				text.Reset()
			}
		}
		for _, c := range r.text {
			switch {
			case c == '\r' || c == '\n' && !wrap && !stack:
				continue
			case c == '\t':
				c = ' '
			}
			if stack && n > 0 && c != '\n' {
				flush()
				out = append(out, layout.Span{Kind: layout.LineBreakSpan, Style: r.style})
			}
			n++
			if c == '\n' {
				flush()
				if !stack {
					out = append(out, layout.Span{Kind: layout.LineBreakSpan, Style: r.style})
				}
				continue
			}
			text.WriteRune(c)
		}
		flush()
	}
	return out
}

// lines breaks a shaped paragraph at one width and places the lines under each
// other from the top left.
func lines(s *layout.Shaped, width layout.Length) (out []*layout.Line, height layout.Length) {
	for at := 0; ; {
		l := s.Line(at, width)
		l.Shift(0, height)
		height += l.Height
		out = append(out, &l)
		if l.Last || l.Next <= at {
			return out, height
		}
		at = l.Next
	}
}

// One string can stand in any number of cells, so the long ones are set whole
// only up to a total: cells above longText characters or longRuns runs count
// towards maxLongText, a run as runCost characters. Past it such a cell is cut
// to cutText characters in cutRuns runs.
const (
	longText    = 1024
	longRuns    = 64
	runCost     = 64
	maxLongText = 1 << 20
	cutText     = 128
	cutRuns     = 8
)

// bounded is the runs of a cell, or their beginning when long cells have had
// their share.
func (b *builder) bounded(runs []run) []run {
	n := runeCount(runs)
	if n <= longText && len(runs) <= longRuns {
		return runs
	}
	if cost := n + runCost*len(runs); cost <= maxLongText-b.long {
		b.long += cost
		return runs
	}
	b.note("layout.long-text")
	var out []run
	left := cutText
	for _, r := range runs[:min(len(runs), cutRuns)] {
		for i := range r.text {
			if left == 0 {
				r.text = r.text[:i]
				break
			}
			left--
		}
		out = append(out, r)
		if left == 0 {
			break
		}
	}
	return out
}

// cellText is the text of one cell, set in the cell's own unscaled
// coordinates: the origin is its top left corner.
type cellText struct {
	lines []*layout.Line
	// left and right bound what shows, spilled over neighbours included.
	left, right layout.Length
	// width is that of the cell or cells the text is set in.
	width layout.Length
	// first and last are the columns the text shows in.
	first, last int
	// turn, about cx and cy, is that of rotated text, which is not clipped.
	turn   int32
	cx, cy layout.Length
}

// place is what setText needs to know about where a cell is.
type place struct {
	ref           spreadsheet.Ref
	width, height layout.Length
	cols          int // columns of the cell, 1 unless merged
	merged        bool
}

// setText sets the text of a cell, nil when it shows none.
func (b *builder) setText(p *plan, c spreadsheet.Cell, st *cellStyle, at place) (*cellText, error) {
	a := st.Alignment
	horizontal := a.Horizontal
	if horizontal == "general" {
		horizontal = ""
	}
	if horizontal == "centerContinuous" && !at.merged {
		for col := at.ref.Column + 1; col <= spreadsheet.MaxColumns && col-at.ref.Column <= maxSpill; col++ {
			n := p.s.CellAt(at.ref.Row, col)
			if n.Type() != spreadsheet.Empty || p.merged(at.ref.Row, col) >= 0 ||
				b.style(n.StyleIndex()).Alignment.Horizontal != "centerContinuous" {
				break
			}
			at.width += p.widths.of(col)
			at.cols++
		}
	}
	full := at.width
	if st.hideValue {
		return nil, nil
	}
	stack := a.Rotation == 255
	rotation := a.Rotation
	if rotation < 0 || rotation > 180 {
		rotation = 0
	}
	wrap := a.WrapText || horizontal == "justify" || horizontal == "distributed" ||
		a.Vertical == "justify" || a.Vertical == "distributed"
	indent := layout.Length(0)
	if horizontal == "left" || horizontal == "right" || horizontal == "distributed" {
		indent = layout.Length(max(0, min(a.Indent, 250))) * 3 * b.space
	}
	room := max(0, at.width-padLeft-padRight-indent)

	value, err := b.display(c, st, room)
	if err != nil || value.isEmpty() {
		return nil, err
	}
	value.runs = b.bounded(value.runs)
	kind := value.kind
	if horizontal == "" {
		switch kind {
		case spreadsheet.Number:
			horizontal = "right"
		case spreadsheet.Bool, spreadsheet.Error:
			horizontal = "center"
		default:
			horizontal = "left"
		}
		if stack {
			horizontal = "center"
		}
	}

	number := kind != spreadsheet.String
	turned := rotation != 0
	out := &cellText{first: at.ref.Column, last: at.ref.Column + at.cols - 1, right: at.width, width: full}
	// One line of one style, which needs no paragraph unless it turns out too
	// wide for what the cell asks of it.
	if len(value.runs) == 1 && value.fill < 0 && !wrap && !stack && !turned && a.ReadingOrder != 2 && horizontal != "fill" {
		if l, subs, ok := b.setter.Single(value.runs[0].text, value.runs[0].style); ok {
			total := l.Right + trailing(value.runs, b)
			if total <= room || !number && !(a.ShrinkToFit && room > 0) {
				b.substituted(subs)
				out.lines = []*layout.Line{l}
				b.across(p, out, at, total, indent, horizontal, number, a.ShrinkToFit)
				down(out, at, l.Height, a.Vertical)
				return out, nil
			}
		}
	}

	paragraph := layout.Paragraph{RightToLeft: a.ReadingOrder == 2, Mark: value.runs[0].style}
	shape := func() (*layout.Shaped, layout.Length, error) {
		paragraph.Spans = spans(value.runs, wrap, stack)
		s, err := b.shape(paragraph)
		if err != nil {
			return nil, 0, err
		}
		_, widest := s.Widths()
		return s, widest + trailing(value.runs, b), nil
	}
	s, total, err := shape()
	if err != nil {
		return nil, err
	}

	switch {
	case value.fill >= 0:
		// The character that fills the cell.
		unit, err := b.measure(string(value.fillChar), value.runs[0].style)
		if err != nil {
			return nil, err
		}
		if n := int((room - total) / max(unit, layout.Point/4)); n > 0 {
			r := run{strings.Repeat(string(value.fillChar), min(n, 4096)), value.runs[0].style}
			value.runs = append(value.runs[:value.fill:value.fill], append([]run{r}, value.runs[value.fill:]...)...)
			if s, total, err = shape(); err != nil {
				return nil, err
			}
		}
	case a.ShrinkToFit && !wrap && total > room && room > 0:
		for i := range value.runs {
			st := *value.runs[i].style
			st.Size = max(layout.Point, layout.Length(math.Floor(float64(st.Size)*float64(room)/float64(total))))
			value.runs[i].style = &st
		}
		paragraph.Mark = value.runs[0].style
		if s, total, err = shape(); err != nil {
			return nil, err
		}
	case number && !turned && !stack && total > room && value.fillChar == 0:
		// A value that does not fit is not cut short: the cell fills with #.
		style := value.runs[0].style
		unit, err := b.measure("#", style)
		if err != nil {
			return nil, err
		}
		n := max(0, min(int(room/max(unit, layout.Point/4)), 4096))
		value.runs, wrap = []run{{strings.Repeat("#", n), style}}, false
		if s, total, err = shape(); err != nil {
			return nil, err
		}
	case horizontal == "fill" && total > 0:
		if n := int(min(room/total, layout.Length(4096/max(1, runeCount(value.runs))))); n > 1 {
			one := value.runs
			for range n - 1 {
				value.runs = append(value.runs, one...)
			}
			if s, total, err = shape(); err != nil {
				return nil, err
			}
		}
	}

	switch horizontal {
	case "center", "centerContinuous":
		paragraph.Align = layout.AlignCenter
	case "right":
		paragraph.Align = layout.AlignEnd
		if paragraph.RightToLeft {
			paragraph.Align = layout.AlignStart
		}
	case "justify":
		paragraph.Align = layout.AlignJustify
	case "distributed":
		paragraph.Align = layout.AlignDistribute
	}

	// aligned is s set as paragraph.Align now says.
	aligned := func() (*layout.Shaped, error) {
		if a, ok := b.setter.Aligned(s, paragraph.Align); ok {
			return a, nil
		}
		a, _, err := shape()
		return a, err
	}
	var height layout.Length
	switch {
	case turned && !stack:
		return b.rotate(out, s, total, wrap, rotation, horizontal, a.Vertical, at)
	case wrap || stack:
		width := room
		if stack {
			width = max(room, total)
		}
		if s, err = aligned(); err != nil {
			return nil, err
		}
		out.lines, height = lines(s, width)
		dx := padLeft
		if horizontal == "left" {
			dx += indent
		}
		for _, l := range out.lines {
			l.Shift(dx, 0)
		}
	default:
		// Lines of no set width start from the left.
		paragraph.Align = layout.AlignStart
		if paragraph.RightToLeft {
			paragraph.Align = layout.AlignEnd
		}
		if s, err = aligned(); err != nil {
			return nil, err
		}
		out.lines, height = lines(s, unbounded)
		b.across(p, out, at, total, indent, horizontal, number, a.ShrinkToFit)
	}
	down(out, at, height, a.Vertical)
	return out, nil
}

// across places lines that are not broken across their cell, and lets text
// that is wider spill over its neighbours.
func (b *builder) across(p *plan, out *cellText, at place, total, indent layout.Length, horizontal string, number, shrink bool) {
	var x layout.Length
	switch horizontal {
	case "right":
		x = at.width - padRight - indent - total
	case "center", "centerContinuous":
		x = padLeft + (at.width-padLeft-padRight-total)/2
	default:
		x = padLeft + indent
	}
	for _, l := range out.lines {
		l.Shift(x, 0)
	}
	if !number && !at.merged && at.cols == 1 && !shrink && horizontal != "fill" {
		b.spill(p, out, at, -x, x+total-at.width)
	}
}

// down places lines of the given height in their cell.
func down(out *cellText, at place, height layout.Length, vertical string) {
	if at.cols > 1 && !at.merged {
		out.last = at.ref.Column + at.cols - 1
	}
	dy := at.height - height
	switch vertical {
	case "top", "justify", "distributed":
		dy = 0
	case "center":
		dy /= 2
	}
	for _, l := range out.lines {
		l.Shift(0, dy)
	}
}

// maxSpill bounds how many columns a text reaches into.
const maxSpill = 256

// spill lets text that is wider than its cell show over the empty cells beside
// it, as far as it needs on each side.
func (b *builder) spill(p *plan, out *cellText, at place, left, right layout.Length) {
	free := func(col int) bool {
		return col >= 1 && col <= spreadsheet.MaxColumns && p.s.CellAt(at.ref.Row, col).Type() == spreadsheet.Empty &&
			p.merged(at.ref.Row, col) < 0
	}
	// On a mirrored sheet the columns after a cell are to its left.
	step := 1
	if p.mirror != 0 {
		step = -1
	}
	for col := at.ref.Column - step; left > 0 && max(col-at.ref.Column, at.ref.Column-col) <= maxSpill && free(col); col -= step {
		w := p.widths.of(col)
		out.left, left, out.first, out.last = out.left-w, left-w, min(out.first, col), max(out.last, col)
	}
	for col := at.ref.Column + step; right > 0 && max(col-at.ref.Column, at.ref.Column-col) <= maxSpill && free(col); col += step {
		w := p.widths.of(col)
		out.right, right, out.first, out.last = out.right+w, right-w, min(out.first, col), max(out.last, col)
	}
}

// rotate sets turned text: a level block, turned about its centre, whose
// bounds then sit in the cell as its alignment says (ECMA-376 Part 1, 18.8.1:
// 1 to 90 degrees counterclockwise, 91 to 180 clockwise).
func (b *builder) rotate(out *cellText, s *layout.Shaped, total layout.Length, wrap bool, rotation int,
	horizontal, vertical string, at place) (*cellText, error) {
	degrees := rotation
	out.turn = int32(-degrees * 60000)
	if rotation > 90 {
		degrees = rotation - 90
		out.turn = int32(degrees * 60000)
	}
	width := total
	if wrap {
		width = max(0, min(total, at.height))
	}
	var height layout.Length
	out.lines, height = lines(s, width)
	sin, cos := math.Sincos(float64(degrees) * math.Pi / 180)
	sin, cos = math.Abs(sin), math.Abs(cos)
	w, h := float64(width), float64(height)
	bw := layout.Length(math.Round(float64(w*cos) + float64(h*sin)))
	bh := layout.Length(math.Round(float64(w*sin) + float64(h*cos)))
	switch horizontal {
	case "right":
		out.cx = at.width - padRight - bw/2
	case "center", "centerContinuous":
		out.cx = at.width / 2
	default:
		out.cx = padLeft + bw/2
	}
	switch vertical {
	case "top":
		out.cy = bh / 2
	case "center":
		out.cy = at.height / 2
	default:
		out.cy = at.height - bh/2
	}
	for _, l := range out.lines {
		l.Shift(out.cx-width/2, out.cy-height/2)
	}
	return out, nil
}

// trailing is the width of the spaces at the end of a text, which align with
// the rest of it.
func trailing(runs []run, b *builder) layout.Length {
	var out layout.Length
	for i := len(runs) - 1; i >= 0; i-- {
		t := runs[i].text
		kept := strings.TrimRight(t, " ")
		if n := len(t) - len(kept); n > 0 {
			if two, err := b.measure("a a", runs[i].style); err == nil {
				if one, err := b.measure("aa", runs[i].style); err == nil {
					out += layout.Length(n) * (two - one)
				}
			}
		}
		if kept != "" {
			break
		}
	}
	return out
}

func runeCount(runs []run) (n int) {
	for _, r := range runs {
		n += utf8.RuneCountInString(r.text)
	}
	return n
}
