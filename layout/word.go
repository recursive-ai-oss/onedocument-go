package layout

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

type config struct {
	fonts    *Fonts
	embedded bool
	maxPages int
}

// Option configures [Layout].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithFonts sets the fonts to draw with. Layout fails without a font.
func WithFonts(f *Fonts) Option { return option(func(c *config) { c.fonts = f }) }

// WithEmbeddedFonts also uses the fonts the document embeds, before those of
// [WithFonts].
func WithEmbeddedFonts() Option { return option(func(c *config) { c.embedded = true }) }

// DefaultMaxPages is the page limit without [WithMaxPages].
const DefaultMaxPages = 10_000

// WithMaxPages bounds the pages. Layout stops there and notes
// "layout.page-limit". Zero or less is [DefaultMaxPages].
func WithMaxPages(n int) Option { return option(func(c *config) { c.maxPages = n }) }

// Layout lays out a document, in the reading that accepts its tracked changes.
// The document is only read. It fails with [diag.ErrUnsupported] without a
// font to draw with, and with the errors of reading the document.
func Layout(d *document.Document, options ...Option) (*Result, error) {
	return LayoutContext(context.Background(), d, options...)
}

// LayoutContext is [Layout] that stops when the context is done.
func LayoutContext(ctx context.Context, d *document.Document, options ...Option) (*Result, error) {
	c := config{}
	for _, o := range options {
		o.apply(&c)
	}
	if c.maxPages <= 0 {
		c.maxPages = DefaultMaxPages
	}
	if c.fonts == nil {
		c.fonts = NewFonts()
	}
	if c.embedded {
		var own []*fontEntry
		for _, e := range d.EmbeddedFonts() {
			faces, err := parseFaces(e.Data, e.Family)
			if err != nil || len(faces) == 0 {
				continue
			}
			faces[0].bold, faces[0].italic = e.Bold, e.Italic
			own = append(own, faces[0])
		}
		if own != nil {
			c.fonts = c.fonts.with(own)
		}
	}
	b := &builder{
		ctx: ctx, doc: d, fonts: c.fonts, cache: newFontCache(), settings: d.LayoutSettings(),
		interval: twips(d.DefaultTabStop()), styles: map[document.RunFormat]*Style{},
		notes: map[string]bool{}, subs: map[string]Substitution{}, stories: map[storyKey]*story{},
	}
	f := &flow{b: b, maxPages: c.maxPages, res: &Result{CompatibilityMode: b.settings.CompatibilityMode}}
	if err := f.run(); err != nil {
		return nil, err
	}
	for code := range b.notes {
		f.res.Notes = append(f.res.Notes, code)
	}
	slices.Sort(f.res.Notes)
	for _, s := range b.subs {
		f.res.Substitutions = append(f.res.Substitutions, s)
	}
	slices.SortFunc(f.res.Substitutions, func(a, b Substitution) int { return strings.Compare(a.Requested, b.Requested) })
	return f.res, nil
}

// block is a paragraph or a table ready to be placed.
type block interface{ isBlock() }

type paraBlock struct {
	para   document.Paragraph
	shaped *Shaped
	style  string
	// before and after are the spacing around the paragraph.
	before, after                          Length
	contextual, keepNext, keepLines, widow bool
	pageBreakBefore, numbered, rtl         bool
	indentStart, indentEnd, firstLine      Length
	fill                                   string
	top, bottom, left, right, between      document.Border
	// joinsAbove and joinsBelow mark neighbours in one bordered group.
	joinsAbove, joinsBelow bool
	mark                   *Style

	// The lines at cachedWidth, kept while the paragraph is tried on a page.
	cached      []frag
	cachedWidth Length
}

func (*paraBlock) isBlock() {}

type builder struct {
	ctx      context.Context
	doc      *document.Document
	fonts    *Fonts
	cache    *fontCache
	settings document.LayoutSettings
	interval Length
	styles   map[document.RunFormat]*Style
	notes    map[string]bool
	subs     map[string]Substitution
	stories  map[storyKey]*story
	// fields holds, for every open complex field, whether its result has
	// started.
	fields []bool
}

func (b *builder) note(code string) { b.notes[code] = true }

func (b *builder) shape(p Paragraph) (*Shaped, error) {
	s, err := b.fonts.shape(p, b.cache)
	if err != nil {
		return nil, err
	}
	for _, sub := range s.Substitutions() {
		if _, ok := b.subs[sub.Requested]; !ok {
			b.subs[sub.Requested] = sub
		}
	}
	return s, nil
}

var highlights = map[string]string{
	"black": "000000", "blue": "0000FF", "cyan": "00FFFF", "green": "00FF00", "magenta": "FF00FF", "red": "FF0000",
	"yellow": "FFFF00", "white": "FFFFFF", "darkBlue": "000080", "darkCyan": "008080", "darkGreen": "008000",
	"darkMagenta": "800080", "darkRed": "800000", "darkYellow": "808000", "darkGray": "808080", "lightGray": "C0C0C0",
}

func rgb(c document.Color) string {
	if r, g, b, ok := c.RGB(); ok {
		const hex = "0123456789ABCDEF"
		return string([]byte{hex[r>>4], hex[r&15], hex[g>>4], hex[g&15], hex[b>>4], hex[b&15]})
	}
	return ""
}

func (b *builder) style(f document.RunFormat) *Style {
	if s, ok := b.styles[f]; ok {
		return s
	}
	s := &Style{
		Font: f.ASCII, HighFont: f.HighANSI, EastAsiaFont: f.EastAsia, ComplexFont: f.ComplexScript,
		EastAsiaHint: f.FontHint == "eastAsia",
		Size:         Length(max(0, min(f.Size, 3276))) * halfPoint, SizeComplex: Length(max(0, min(f.SizeComplex, 3276))) * halfPoint,
		Bold: f.Bold, Italic: f.Italic, BoldComplex: f.BoldComplex, ItalicComplex: f.ItalicComplex,
		Complex: f.Complex || f.RightToLeft, Caps: f.Caps, SmallCaps: f.SmallCaps,
		LetterSpacing: twips(f.Spacing), Scale: f.Scale,
		Raise:       Length(max(-3168, min(f.Position, 3168))) * halfPoint,
		Superscript: f.VerticalAlign == document.Superscript, Subscript: f.VerticalAlign == document.Subscript,
		Kern: Length(max(0, min(f.Kern, 3276))) * halfPoint, Language: f.Language,
		Color: rgb(f.Color), UnderlineColor: rgb(f.UnderlineColor), Fill: rgb(f.Fill),
		Underline: f.Underline, Highlight: highlights[f.Highlight],
		Strike: f.Strike, DoubleStrike: f.DoubleStrike,
	}
	b.styles[f] = s
	return s
}

// The characters of the Symbol and Wingdings fonts that lists commonly use, for
// when the font is not there.
var symbolBullets = map[string]map[rune]rune{
	"symbol":    {0xF0B7: '•', 0xF0A8: '♦', 0xF0D8: 'Ø', 0xF02D: '−'},
	"wingdings": {0xF0A7: '▪', 0xF0FC: '✓', 0xF0D8: '➢', 0xF076: '❖', 0xF0A8: '◻', 0xF06C: '●', 0xF06E: '■', 0xF071: '❑'},
}

// symbol sets text in a symbol font, or in Unicode when the font is not in the
// set.
func (b *builder) symbol(text, font string, style *Style) (string, *Style) {
	if m, ok := symbolBullets[strings.ToLower(font)]; ok && b.fonts.find(font, false, false) == nil {
		return strings.Map(func(r rune) rune {
			if to, ok := m[r|0xF000]; ok {
				return to
			}
			return r
		}, text), style
	}
	s := *style
	s.Font, s.HighFont, s.EastAsiaFont, s.ComplexFont = font, font, font, font
	return text, &s
}

// spans reads the content of a paragraph. pos counts the positions of the
// paragraph as document.Position does.
func (b *builder) spans(p document.Paragraph, out []Span) []Span {
	pos := 0
	for run, it := range p.Items() {
		at := pos
		pos += it.Len()
		switch it.Kind {
		case document.FieldBeginItem:
			if len(b.fields) < 1000 {
				b.fields = append(b.fields, false)
			}
			continue
		case document.FieldSeparateItem:
			if n := len(b.fields); n > 0 {
				b.fields[n-1] = true
			}
			continue
		case document.FieldEndItem:
			if n := len(b.fields); n > 0 {
				b.fields = b.fields[:n-1]
			}
			continue
		case document.MathItem:
			b.note("layout.math-skipped")
			continue
		}
		if slices.Contains(b.fields, false) || run.IsZero() {
			continue
		}
		format := run.Format()
		if format.Hidden {
			continue
		}
		if format.Border.Visible() {
			b.note("layout.run-border-skipped")
		}
		sp := Span{Style: b.style(format), Source: run, Start: at}
		switch it.Kind {
		case document.TextItem:
			sp.Text = it.Text
		case document.TabItem, document.PositionalTabItem:
			sp.Kind = TabSpan
		case document.LineBreakItem:
			sp.Kind = LineBreakSpan
		case document.PageBreakItem:
			sp.Kind = PageBreakSpan
		case document.ColumnBreakItem:
			sp.Kind = ColumnBreakSpan
		case document.NoBreakHyphenItem:
			sp.Text = "\u2011"
		case document.SoftHyphenItem:
			sp.Text = "\u00ad"
		case document.SymbolItem:
			sp.Text, sp.Style = b.symbol(it.Text, it.Font(), sp.Style)
		case document.DrawingItem:
			g, ok := it.Drawing()
			if !ok || g.Floating {
				b.note("layout.drawing-skipped")
				continue
			}
			sp.Kind = ObjectSpan
			sp.Width = Length(max(0, min(g.Width, 1<<36))) * emu
			sp.Height = Length(max(0, min(g.Height, 1<<36))) * emu
		case document.VMLItem:
			b.note("layout.drawing-skipped")
			continue
		case document.FootnoteReferenceItem, document.EndnoteReferenceItem:
			b.note("layout.note-skipped")
			continue
		case document.PageNumberItem:
			b.note("layout.field-skipped")
			continue
		default:
			continue
		}
		out = append(out, sp)
	}
	return out
}

// autoSpacing is the space Word puts for automatic spacing.
const autoSpacing = 14 * Point

// paragraph makes a block of one paragraph, or of several whose paragraph marks
// are tracked deletions. The formatting is that of the last, whose mark stays.
func (b *builder) paragraph(parts []document.Paragraph, pitch Length) (*paraBlock, error) {
	p := parts[len(parts)-1]
	f := p.Format()
	mark := b.style(p.MarkFormat())
	pb := &paraBlock{
		para: parts[0], style: f.StyleID, mark: mark,
		before: max(0, twips(f.SpaceBefore)), after: max(0, twips(f.SpaceAfter)),
		contextual: f.ContextualSpacing, keepNext: f.KeepNext, keepLines: f.KeepLines, widow: f.WidowControl,
		pageBreakBefore: f.PageBreakBefore, numbered: !f.SuppressLineNumbers, rtl: f.RightToLeft,
		indentStart: twips(f.IndentStart), indentEnd: twips(f.IndentEnd), firstLine: twips(f.FirstLineIndent),
		fill: rgb(f.Fill),
		top:  f.BorderTop, bottom: f.BorderBottom, left: f.BorderLeft, right: f.BorderRight, between: f.BorderBetween,
	}
	if f.AutoBefore {
		pb.before = autoSpacing
	}
	if f.AutoAfter {
		pb.after = autoSpacing
	}
	in := Paragraph{
		Mark: mark, RightToLeft: f.RightToLeft,
		IndentStart: pb.indentStart, IndentEnd: pb.indentEnd, FirstLine: pb.firstLine,
		TabInterval: b.interval, BreakAnywhere: !f.WordWrap,
		NoExpandBeforeBreak: b.settings.NoExpandBeforeBreak,
	}
	if f.SnapToGrid {
		in.GridPitch = pitch
	}
	for _, part := range parts {
		in.Spans = b.spans(part, in.Spans)
	}
	switch f.Alignment {
	case document.AlignCenter:
		in.Align = AlignCenter
	case document.AlignEnd:
		in.Align = AlignEnd
	case document.AlignJustify, document.AlignLowKashida, document.AlignMediumKashida, document.AlignHighKashida:
		in.Align = AlignJustify
	case document.AlignDistribute, document.AlignThaiDistribute:
		in.Align = AlignDistribute
	}
	switch v := f.LineSpacing.Value; f.LineSpacing.Rule {
	case document.LineAtLeast:
		in.Spacing = LineSpacing{Rule: SpacingAtLeast, Height: max(0, twips(document.Twips(v)))}
	case document.LineExactly:
		in.Spacing = LineSpacing{Rule: SpacingExactly, Height: max(0, twips(document.Twips(v)))}
	default:
		in.Spacing = LineSpacing{Multiple: int(max(0, v))}
	}
	for _, t := range f.Tabs {
		tab := Tab{Position: twips(t.Position), Leader: t.Leader}
		switch t.Alignment {
		case "center":
			tab.Kind = TabCenter
		case "end", "right":
			tab.Kind = TabEnd
		case "decimal":
			tab.Kind = TabDecimal
		case "bar":
			tab.Kind = TabBar
		case "clear":
			in.Tabs = slices.DeleteFunc(in.Tabs, func(o Tab) bool { return o.Position == tab.Position })
			continue
		}
		if len(in.Tabs) < 256 {
			in.Tabs = append(in.Tabs, tab)
		}
	}
	if l, ok := p.ListLabel(); ok && l.Text != "" && !l.Run.Hidden {
		label := &Label{Text: l.Text, Style: b.style(l.Run)}
		if l.Format == "bullet" {
			label.Text, label.Style = b.symbol(l.Text, label.Style.Font, label.Style)
		}
		switch l.Justification {
		case document.AlignCenter:
			label.Align = AlignCenter
		case document.AlignEnd:
			label.Align = AlignEnd
		}
		switch l.Suffix {
		case "space":
			label.Suffix = SuffixSpace
		case "nothing":
			label.Suffix = SuffixNothing
		}
		in.Label = label
	}
	// A paragraph hidden with its mark takes no room.
	if mf := p.MarkFormat(); mf.Hidden && len(in.Spans) == 0 {
		return nil, nil
	}
	s, err := b.shape(in)
	if err != nil {
		return nil, err
	}
	pb.shaped = s
	return pb, nil
}

// maxTableDepth bounds tables inside tables.
const maxTableDepth = 16

// blocks reads the content of a story or a cell. pitch is that of the document
// grid, 0 for none.
func (b *builder) blocks(blocks []document.Block, pitch Length, depth int) ([]block, error) {
	var out []block
	var joined []document.Paragraph
	for i, bl := range blocks {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		switch v := bl.(type) {
		case document.Paragraph:
			joined = append(joined, v)
			if v.JoinsNextIn(document.Accepted) && i+1 < len(blocks) {
				if _, ok := blocks[i+1].(document.Paragraph); ok && len(joined) < 1000 && sectionBreak(v).IsZero() {
					continue
				}
			}
			pb, err := b.paragraph(joined, pitch)
			if err != nil {
				return nil, err
			}
			joined = nil
			if pb != nil {
				out = append(out, pb)
			}
		case document.Table:
			if depth >= maxTableDepth {
				b.note("layout.table-depth")
				continue
			}
			tb, err := b.table(v, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, tb)
		}
	}
	groupBorders(out)
	return out, nil
}

// groupBorders joins the borders of neighbouring paragraphs that have the same
// ones (ECMA-376 Part 1, 17.3.1.24).
func groupBorders(blocks []block) {
	for i := 1; i < len(blocks); i++ {
		a, ok := blocks[i-1].(*paraBlock)
		c, ok2 := blocks[i].(*paraBlock)
		if !ok || !ok2 {
			continue
		}
		bordered := a.top.Visible() || a.bottom.Visible() || a.left.Visible() || a.right.Visible()
		if bordered && a.top == c.top && a.bottom == c.bottom && a.left == c.left && a.right == c.right &&
			a.indentStart == c.indentStart && a.indentEnd == c.indentEnd {
			a.joinsBelow, c.joinsAbove = true, true
		}
	}
}

func sectionBreak(p document.Paragraph) markup.Node {
	n := p.Node()
	space := n.NamespaceURI()
	return n.Child(space, "pPr").Child(space, "sectPr")
}

// pageNumber writes a page number in a section's number format.
func pageNumber(n int, format string) string {
	switch format {
	case "lowerRoman", "upperRoman":
		if n > 0 && n < 100_000 {
			s := roman(n)
			if format == "upperRoman" {
				s = strings.ToUpper(s)
			}
			return s
		}
	case "lowerLetter", "upperLetter":
		if n > 0 && n <= 26*30 {
			s := strings.Repeat(string(rune('a'+(n-1)%26)), (n-1)/26+1)
			if format == "upperLetter" {
				s = strings.ToUpper(s)
			}
			return s
		}
	}
	return strconv.Itoa(n)
}

func roman(n int) string {
	var b strings.Builder
	for _, r := range [...]struct {
		v int
		s string
	}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
		for n >= r.v {
			b.WriteString(r.s)
			n -= r.v
		}
	}
	return b.String()
}

var errNoBody = diag.NewError(diag.ErrFormat, "layout.no-body", diag.Location{}, "the document has no body")
