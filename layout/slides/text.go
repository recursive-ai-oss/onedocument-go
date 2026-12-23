package slides

import (
	"context"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/dmlmath"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
)

type builder struct {
	// groups are those around the shape being placed, outermost first.
	groups []*presentation.Shape
	ctx    context.Context
	p      *presentation.Presentation
	fonts  *layout.Fonts
	config config
	setter textset.Setter
	notes  map[string]bool
	subs   map[string]layout.Substitution

	// What the slides inherit, read once.
	resolved *presentation.ResolveCache

	// Those of the slide being laid out.
	res     *presentation.Resolution
	current *presentation.Slide
	number  int
	colors  drawing.ColorContext
}

func (b *builder) note(code string) { b.notes[code] = true }

// paragraph is a shaped paragraph and the room around it.
type paragraph struct {
	shaped        *layout.Shaped
	before, after layout.Length
	align         layout.Align
	rtl           bool
}

// counter is where the automatic numbering of one level stands.
type counter struct {
	scheme   string
	start, n int
}

// stacked reports upright characters stacked one above the other.
func stacked(vert string) bool { return vert == "wordArtVert" || vert == "wordArtVertRtl" }

// body sets the text of a shape in area, adding to block the turn that vertical
// text needs.
func (b *builder) body(text presentation.Text, area layout.Rect, block *layout.Block) ([]*layout.Line, []layout.Fill, error) {
	props := text.Body
	var turn int32
	switch props.Vertical.Value {
	case "vert", "eaVert":
		turn = layout.FullTurn / 4
	case "mongolianVert":
		turn = layout.FullTurn / 4
		b.note("layout.vertical-text")
	case "vert270":
		turn = layout.FullTurn / 4 * 3
	}
	if props.Vertical.Value == "eaVert" {
		b.note("layout.vertical-text")
	}
	if props.Warp.Set && props.Warp.Value != "textNoShape" {
		b.note("layout.text-warp")
	}
	if turn != 0 {
		// The text is set level in a box that the turn brings onto the area.
		cx, cy := area.X+area.Width/2, area.Y+area.Height/2
		area = layout.Rect{X: cx - area.Height/2, Y: cy - area.Width/2, Width: area.Height, Height: area.Width}
		block.Turns = append(block.Turns, layout.Turn{Angle: turn, X: cx, Y: cy})
	}
	lines, height, err := b.flow(text, area.Width, area.Height)
	if err != nil {
		return nil, nil, err
	}
	fills := anchor(lines, height, area, props)
	return lines, fills, nil
}

// anchor moves lines set from the origin to their place in area (ECMA-376 Part
// 1, 20.1.10.60), and returns what their styles paint.
func anchor(lines []*layout.Line, height layout.Length, area layout.Rect, props drawing.BodyProperties) []layout.Fill {
	free := area.Height - height
	var dx, dy layout.Length
	spread := layout.Length(0)
	switch props.Anchor.Value {
	case "ctr":
		dy = free / 2
	case "b":
		dy = free
	case "just", "dist":
		if free > 0 && len(lines) > 1 && props.Columns.Value <= 1 {
			spread = free
		} else if free > 0 && props.Anchor.Value == "dist" {
			dy = free / 2
		}
	}
	if props.AnchorCenter.Value {
		var left, right layout.Length
		found := false
		for _, l := range lines {
			x, r := l.X, l.Right
			if len(l.Words) == 0 {
				continue
			}
			if l.Label != nil {
				x, r = min(x, l.Label.X), max(r, l.Label.Right)
			}
			if !found {
				left, right, found = x, r, true
			}
			left, right = min(left, x), max(right, r)
		}
		if found {
			dx = (area.Width-(right-left))/2 - left
		}
	}
	var fills []layout.Fill
	for i, l := range lines {
		extra := layout.Length(0)
		if spread > 0 {
			extra = spread * layout.Length(i) / layout.Length(len(lines)-1)
		}
		l.Shift(area.X+dx, area.Y+dy+extra)
		fills = append(fills, l.Decorate()...)
	}
	return fills
}

// flow sets the paragraphs of a text body in columns of a box of the given
// size, from its top left corner, and returns the lines and the height of the
// tallest column.
func (b *builder) flow(text presentation.Text, width, height layout.Length) ([]*layout.Line, layout.Length, error) {
	props := text.Body
	columns := layout.Length(max(1, min(props.Columns.Value, 16)))
	gap := max(0, emu(props.ColumnSpacing.Value))
	wrap := props.Wrap.Value != "none"
	if !wrap || stacked(props.Vertical.Value) {
		columns = 1
	}
	column := max(0, (width-(columns-1)*gap)/columns)
	shaped, err := b.paragraphs(text)
	if err != nil {
		return nil, 0, err
	}
	room := column
	if !wrap {
		for _, p := range shaped {
			_, widest := p.shaped.Widths()
			room = max(room, widest)
		}
	}

	var lines []*layout.Line
	var y, tallest layout.Length
	col, inColumn := layout.Length(0), 0
	for i, p := range shaped {
		if err := b.ctx.Err(); err != nil {
			return nil, 0, err
		}
		if i > 0 || props.SpaceFirstLast.Value {
			y += p.before
		}
		// Unwrapped text grows from the side it is aligned to.
		offset := layout.Length(0)
		switch end := p.align == layout.AlignEnd != p.rtl; {
		case wrap:
		case p.align == layout.AlignCenter:
			offset = (width - room) / 2
		case end:
			offset = width - room
		}
		for at := 0; ; {
			l := p.shaped.Line(at, room)
			if col < columns-1 && inColumn > 0 && y+l.Height > height {
				col, y, inColumn = col+1, 0, 0
			}
			place := col
			if props.RightToLeftColumns.Value {
				place = columns - 1 - col
			}
			l.Shift(offset+place*(column+gap), y)
			y += l.Height
			tallest = max(tallest, y)
			inColumn++
			lines = append(lines, &l)
			if l.Last || l.Next <= at {
				break
			}
			at = l.Next
		}
		if i < len(shaped)-1 || props.SpaceFirstLast.Value {
			y += p.after
			tallest = max(tallest, y)
		}
	}
	return lines, tallest, nil
}

func (b *builder) paragraphs(text presentation.Text) ([]paragraph, error) {
	fit := text.Body.Autofit.Value
	scale, reduction := drawing.Percentage(100000), drawing.Percentage(0)
	if fit.Kind == drawing.AutofitShrink {
		if fit.FontScale > 0 {
			scale = min(fit.FontScale, 100000)
		}
		reduction = max(0, min(fit.LineSpacingReduction, 100000))
	}
	stack := stacked(text.Body.Vertical.Value)
	var counters [9]counter
	out := make([]paragraph, 0, len(text.Paragraphs))
	for i := range text.Paragraphs {
		p := &text.Paragraphs[i]
		props := p.Properties
		in := layout.Paragraph{
			RightToLeft:    props.RightToLeft.Value,
			IndentStart:    emu(props.MarginLeft.Value),
			IndentEnd:      emu(props.MarginRight.Value),
			FirstLine:      emu(props.Indent.Value),
			TabInterval:    emu(props.DefaultTabSize.Or(914400)),
			BreakAnywhere:  stack,
			OfficeBrackets: true,
		}
		// Left and right are sides of the box; the core aligns to the start and
		// end of the direction of the text.
		switch props.Align.Value {
		case "ctr":
			in.Align = layout.AlignCenter
		case "r":
			if !in.RightToLeft {
				in.Align = layout.AlignEnd
			}
		case "l":
			if in.RightToLeft {
				in.Align = layout.AlignEnd
			}
		case "just", "justLow":
			in.Align = layout.AlignJustify
		case "dist", "thaiDist":
			in.Align = layout.AlignDistribute
		}
		for _, t := range props.Tabs {
			tab := layout.Tab{Position: emu(t.Position)}
			switch t.Align {
			case "ctr":
				tab.Kind = layout.TabCenter
			case "r":
				tab.Kind = layout.TabEnd
			case "dec":
				tab.Kind = layout.TabDecimal
			}
			in.Tabs = append(in.Tabs, tab)
		}

		var largest layout.Length
		var first *layout.Style
		math := dmlmath.Read(p.Node)
		equations := func(found []equation.Found, base *layout.Style) {
			if len(found) == 0 {
				return
			}
			s := dmlmath.Setter{Fonts: b.fonts, Base: base, Color: b.hex, Owner: p.Node, Note: b.note}
			if first == nil {
				first = base
			}
			largest = max(largest, base.Size)
			in.Mark = base
			in.Spans = s.Append(in.Spans, found)
		}
		for j := range p.Runs {
			run := &p.Runs[j]
			if math.Skip[run.Node] {
				continue
			}
			style := b.style(run, scale)
			equations(math.Before[run.Node], style)
			value := run.Text
			switch {
			case run.Kind == drawing.BreakRun:
				in.Spans = append(in.Spans, layout.Span{Kind: layout.LineBreakSpan, Style: style, Source: run.Node})
				continue
			case run.Field == "slidenum":
				value = strconv.Itoa(b.number)
			case strings.HasPrefix(run.Field, "datetime") && !b.config.now.IsZero():
				value = dateText(run.Field, b.config.now)
			}
			if value == "" {
				continue
			}
			if first == nil {
				first = style
			}
			largest = max(largest, style.Size)
			in.Mark = style
			in.Spans = b.spans(in.Spans, value, style, run, stack)
		}
		if len(math.After) > 0 {
			equations(math.After, b.styleOf(p.End, scale))
		}
		in.Spans = textset.SplitDisplayMath(in.Spans)
		empty := first == nil
		if empty {
			end := b.styleOf(p.End, scale)
			in.Mark, largest = end, end.Size
		}

		if spacing := props.LineSpacing; spacing.Set && spacing.Value.Exact {
			in.Spacing = layout.LineSpacing{Rule: layout.SpacingExactly, Height: points(spacing.Value.Points)}
		} else {
			percent := drawing.Percentage(100000)
			if spacing.Set {
				percent = spacing.Value.Percent
			}
			percent = max(0, min(percent-reduction, 13_200_000))
			in.Spacing = layout.LineSpacing{Multiple: max(1, int(int64(percent)*240/100000))}
		}

		// Empty paragraphs have no mark and do not count.
		if !empty {
			level := max(0, min(props.Level.Value, 8))
			bullet := props.Bullet.Value
			c := &counters[level]
			reset := level + 1
			if bullet.Kind == drawing.BulletNumber {
				start := max(1, min(bullet.StartAt.Or(1), 32767))
				if c.scheme == bullet.Numbers && c.start == start {
					c.n++
				} else {
					*c = counter{scheme: bullet.Numbers, start: start, n: start}
				}
			} else {
				reset = level
			}
			for k := reset; k < len(counters); k++ {
				counters[k] = counter{}
			}
			in.Label = b.label(props, first, c.n, scale)
		}

		shaped, err := b.setter.Shape(in)
		if err != nil {
			return nil, err
		}
		for _, s := range shaped.Substitutions() {
			if _, ok := b.subs[s.Requested]; !ok {
				b.subs[s.Requested] = s
			}
		}
		room := func(s drawing.Opt[drawing.Spacing]) layout.Length {
			switch {
			case !s.Set:
				return 0
			case s.Value.Exact:
				return points(s.Value.Points)
			}
			// A percentage of the size of the text (ECMA-376 Part 1, 21.1.2.2.11).
			return largest / 1000 * layout.Length(max(0, min(s.Value.Percent, 13_200_000))) / 100
		}
		out = append(out, paragraph{shaped: shaped, before: room(props.SpaceBefore), after: room(props.SpaceAfter),
			align: in.Align, rtl: in.RightToLeft})
	}
	return out, nil
}

// spans splits the text of a run at its tabs and breaks, and into single
// characters when they are stacked.
func (b *builder) spans(out []layout.Span, value string, style *layout.Style, run *presentation.ResolvedRun, stack bool) []layout.Span {
	if f := run.Properties.Symbol; f.Set && strings.ContainsFunc(value, isSymbol) {
		text, family := b.setter.Symbol(value, f.Value.Typeface)
		value = text
		if family != "" {
			s := *style
			s.Font, s.HighFont, s.EastAsiaFont, s.ComplexFont = family, family, family, family
			style = &s
		}
	}
	start, from, count := 0, 0, 0
	flush := func(to int) {
		if to > from {
			out = append(out, layout.Span{Text: value[from:to], Style: style, Source: run.Node, Start: start})
		}
	}
	add := func(kind layout.SpanKind) {
		out = append(out, layout.Span{Kind: kind, Style: style, Source: run.Node, Start: count})
	}
	for i, r := range value {
		switch {
		case r == '\t' || r == '\n' || r == '\v':
			flush(i)
			if r == '\t' {
				add(layout.TabSpan)
			} else {
				add(layout.LineBreakSpan)
			}
			from, start = i+1, count+1
		case stack && i > 0:
			flush(i)
			add(layout.LineBreakSpan)
			from, start = i, count
		}
		count++
	}
	flush(len(value))
	return out
}

func isSymbol(r rune) bool { return r >= 0xF000 && r <= 0xF0FF }

func points(p drawing.TextPoints) layout.Length {
	return layout.Length(max(-400_000, min(int64(p), 400_000))) * (layout.Point / 100)
}

// hex is the colour as RRGGBB, "" when it cannot be told.
func (b *builder) hex(c drawing.Color) string {
	v, ok := c.Resolve(b.colors)
	if !ok {
		return ""
	}
	return drawing.RGB{R: v.R, G: v.G, B: v.B}.Hex()
}

func (b *builder) fillColor(f drawing.Fill) string {
	switch f.Kind {
	case drawing.SolidFill:
		return b.hex(f.Color)
	case drawing.GradientFill:
		if f.Gradient != nil && len(f.Gradient.Stops) > 0 {
			return b.hex(f.Gradient.Stops[0].Color)
		}
	}
	return ""
}

// style is how a run looks, the link colour of the theme included.
func (b *builder) style(run *presentation.ResolvedRun, scale drawing.Percentage) *layout.Style {
	s := b.styleOf(run.Properties, scale)
	if run.Properties.Link.Set {
		// A link takes the theme's link colour unless the run sets its own
		// (ECMA-376 Part 1, 21.1.2.3.5).
		if drawing.ParseRunProperties(run.Node.Child(nsA, "rPr")).Fill.Kind == drawing.FillUnset {
			s.Color = b.hex(drawing.ThemeColorRef("hlink"))
			if s.Underline == "" {
				s.Underline = "single"
			}
		}
	}
	return s
}

const nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"

func (b *builder) styleOf(p drawing.RunProperties, scale drawing.Percentage) *layout.Style {
	size := points(p.Size.Or(1800))
	size = max(layout.Point, size/100*layout.Length(scale)/1000)
	s := &layout.Style{
		Font: p.Latin.Value.Typeface, EastAsiaFont: p.EastAsian.Value.Typeface, ComplexFont: p.ComplexScript.Value.Typeface,
		Size: size, Bold: p.Bold.Value, Italic: p.Italic.Value, BoldComplex: p.Bold.Value, ItalicComplex: p.Italic.Value,
		Caps: p.Caps.Value == "all", SmallCaps: p.Caps.Value == "small",
		LetterSpacing: points(p.Spacing.Value), Language: p.Language.Value,
		Color:          b.fillColor(p.Fill),
		UnderlineColor: b.hex(p.UnderlineColor), Highlight: b.hex(p.Highlight),
		Strike: p.Strike.Value == "sngStrike", DoubleStrike: p.Strike.Value == "dblStrike",
	}
	if p.Fill.Kind == drawing.FillUnset {
		s.Color = b.hex(drawing.ThemeColorRef("tx1"))
	}
	if p.Kerning.Set && p.Kerning.Value > 0 {
		s.Kern = points(p.Kerning.Value)
	}
	switch p.Underline.Value {
	case "", "none":
	case "dbl":
		s.Underline = "double"
	case "heavy":
		s.Underline = "thick"
	default:
		s.Underline = "single"
	}
	if raise := max(-400_000, min(int64(p.Baseline.Value), 400_000)); raise != 0 {
		// The offset is a share of the size; the raised text is set smaller.
		s.Raise = size / 1000 * layout.Length(raise) / 100
		s.Size = max(layout.Point, size*2/3)
	}
	return s
}

// label is the bullet or number of a paragraph, nil for none. It looks like the
// first run unless the paragraph says otherwise (ECMA-376 Part 1, 21.1.2.4).
func (b *builder) label(props drawing.ParagraphProperties, first *layout.Style, n int, scale drawing.Percentage) *layout.Label {
	bullet := props.Bullet.Value
	var text string
	switch bullet.Kind {
	case drawing.BulletCharacter:
		text = bullet.Char
	case drawing.BulletNumber:
		var ok bool
		if text, ok = number(bullet.Numbers, n); !ok {
			b.note("layout.number-format")
		}
	case drawing.BulletPicture:
		b.note("layout.picture-bullet")
		text = "•"
	}
	if text == "" {
		return nil
	}
	style := *first
	style.Underline, style.Highlight, style.Raise, style.Strike, style.DoubleStrike = "", "", 0, false, false
	if size := props.BulletSize.Value; props.BulletSize.Set && !size.FollowText {
		if size.Percent > 0 {
			style.Size = first.Size / 1000 * layout.Length(min(size.Percent, 400_000)) / 100
		} else if size.Points > 0 {
			style.Size = points(size.Points) / 100 * layout.Length(scale) / 1000
		}
		style.Size = max(layout.Point, style.Size)
	}
	if c := props.BulletColor; c.Set && !c.Value.FollowText {
		if color := b.hex(c.Value.Color); color != "" {
			style.Color = color
		}
	}
	if f := props.BulletFont; f.Set && !f.Value.FollowText && f.Value.Font.Typeface != "" && bullet.Kind != drawing.BulletNumber {
		mapped, family := b.setter.Symbol(text, f.Value.Font.Typeface)
		text = mapped
		if family != "" {
			style.Font, style.HighFont, style.EastAsiaFont, style.ComplexFont = family, family, family, family
		}
	}
	label := &layout.Label{Text: text, Style: &style, Suffix: layout.SuffixNothing}
	if props.Indent.Value < 0 {
		label.Suffix = layout.SuffixIndent
	}
	return label
}
