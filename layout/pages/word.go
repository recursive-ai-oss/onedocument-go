package pages

import (
	"cmp"
	"context"
	"recursiveai.org/go/onedocument/internal/sysfonts"
	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/embedfonts/docfonts"
	"recursiveai.org/go/onedocument/internal/fieldhook"
	"recursiveai.org/go/onedocument/internal/pagesink"
	"recursiveai.org/go/onedocument/internal/wordfield"
	"recursiveai.org/go/onedocument/markup"
)

type config struct {
	env   fieldhook.Env
	fonts *layout.Fonts
	// noEmbedded leaves the fonts of the document unused.
	noEmbedded bool
	maxPages   int
	update     bool
}

// Option configures [Layout].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithFonts sets the fonts to draw with. Without it, and with nil, they are
// those installed on the system, read once for the program, so that the layout
// depends on the machine. Layout fails on text that there is no font for.
func WithFonts(f *layout.Fonts) Option { return option(func(c *config) { c.fonts = f }) }

// WithoutEmbeddedFonts leaves the fonts the document embeds unused. Without it
// each serves its own family before the fonts of [WithFonts], unless its
// embedding rights forbid that, which is noted as
// "layout.embedded-font-restricted".
func WithoutEmbeddedFonts() Option { return option(func(c *config) { c.noEmbedded = true }) }

// DefaultMaxPages is the page limit without [WithMaxPages].
const DefaultMaxPages = 10_000

// WithMaxPages bounds the pages. Layout stops there and notes
// "layout.page-limit". Zero or less is [DefaultMaxPages].
func WithMaxPages(n int) Option { return option(func(c *config) { c.maxPages = n }) }

// WithUpdatedFields computes the fields of the document rather than showing
// the results it stores, as a document that asks for its fields to be updated
// does (w:updateFields). Without it PAGE, NUMPAGES, SECTION, SECTIONPAGES,
// PAGEREF, NOTEREF, REF, STYLEREF and SEQ are still computed; with it the
// fields [document.Document.UpdateFields] lists are too, see also [WithTime] and
// [WithFileName]. A locked field shows what it stores, and so does one of
// another type. The document is not changed.
func WithUpdatedFields() Option { return option(func(c *config) { c.update = true }) }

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
		fonts, err := sysfonts.Get()
		if err != nil {
			return nil, err
		}
		c.fonts = fonts
	}
	refused := false
	if !c.noEmbedded {
		c.fonts, refused = docfonts.Prefer(d, c.fonts)
	}
	if described := d.FontDescriptions(); len(described) > 0 {
		hints := make([]textcore.FontHint, len(described))
		for i, f := range described {
			hints[i] = textcore.FontHint{Family: f.Family, Class: f.Class, Panose: f.Panose}
		}
		c.fonts = textset.WithHints(c.fonts, hints...)
	}
	an := &analysis{update: c.update || d.Settings().UpdateFields, fields: fieldhook.New(d, c.env)}
	if err := an.read(d); err != nil {
		return nil, err
	}
	an.headerRuns = an.fields.HeaderRuns()
	styles := map[document.RunFormat]*layout.Style{}
	setter := textset.NewSetter(c.fonts)
	var prev map[factKey]string
	// Values that depend on where things land are those of the pass before,
	// until a pass finds what it assumed.
	for pass := 1; ; pass++ {
		b := &builder{
			ctx: ctx, doc: d, a: an, setter: setter, fonts: c.fonts, settings: d.LayoutSettings(), mathSettings: d.MathSettings(),
			interval: twips(d.DefaultTabStop()), styles: styles,
			notes: map[string]bool{}, subs: map[string]layout.Substitution{}, stories: map[storyKey]*story{},
			prev: prev, used: map[factKey]assumption{}, noteCache: map[noteKey][]frag{}, shownRuns: map[markup.Node]markup.Node{},
			refRuns: make([]markup.Node, len(an.refs)), shown: make([]bool, len(an.refs)), wanted: map[markup.Node]bool{},
		}
		for _, run := range an.headerRuns {
			b.wanted[run] = true
		}
		if refused {
			b.note("layout.embedded-font-restricted")
		}
		b.marks = an.noteMarks(func(*noteInfo) int { return 0 })
		res := &Result{CompatibilityMode: b.settings.CompatibilityMode}
		m := newPageMap(res, b.wanted)
		f := &flow{b: b, sink: pagesink.LayoutFrom(ctx), pass: pass, m: m, maxPages: c.maxPages, res: res}
		if err := f.run(); err != nil {
			return nil, err
		}
		for i, p := range f.res.Pages {
			m.add(i, p)
		}
		prev = make(map[factKey]string, len(b.used))
		settled := true
		for key, u := range b.used {
			prev[key] = u.now(m)
			settled = settled && prev[key] == u.value
		}
		// A pass that only gathered has no pages to give out, so the next one
		// makes them even where nothing changes.
		if (!settled || f.gather) && pass < maxPasses {
			if f.sink != nil && !f.gather {
				f.sink.Reset()
			}
			continue
		}
		if !settled {
			b.note("layout.fields-unsettled")
		}
		for code := range b.notes {
			f.res.Notes = append(f.res.Notes, code)
		}
		slices.Sort(f.res.Notes)
		for _, s := range b.subs {
			f.res.Substitutions = append(f.res.Substitutions, s)
		}
		slices.SortFunc(f.res.Substitutions, func(a, b layout.Substitution) int { return strings.Compare(a.Requested, b.Requested) })
		f.res.starts = blockStarts(an.parts, m)
		f.res.paras = m.paras
		f.res.InlineText = b.inlineText
		return f.res, nil
	}
}

// read collects the sections of the document, the blocks of each and what the
// whole says.
func (a *analysis) read(d *document.Document) error {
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
	var part []document.Block
	for bl := range body.Blocks() {
		part = append(part, bl)
		if p, ok := bl.(document.Paragraph); ok && !sectionBreak(p).IsZero() && len(a.parts) < len(sections)-1 {
			a.parts, part = append(a.parts, part), nil
		}
	}
	a.parts = append(a.parts, part)
	a.sections = sections
	a.between = map[markup.Node][]string{}
	var pending []string
	for c := range body.Node().Elements() {
		switch c.LocalName() {
		case "bookmarkStart":
			if name, ok := c.Attr(c.NamespaceURI(), "name"); ok && len(pending) < 1000 {
				pending = append(pending, name)
			}
		case "p":
			if pending != nil {
				a.between[c], pending = pending, nil
			}
		case "tbl", "sdt":
			pending = nil
		}
	}
	a.scan(d)
	return nil
}

// block is a paragraph or a table ready to be placed.
type block interface{ isBlock() }

type paraBlock struct {
	para document.Paragraph
	// in is what text shapes, and b who shapes it. Layout.Shaped takes many
	// times the room of the text, so it is made when first asked for and
	// dropped once the paragraph is placed.
	in     layout.Paragraph
	b      *builder
	shaped *layout.Shaped
	style  string
	// before and after are the spacing around the paragraph.
	before, after                          layout.Length
	contextual, keepNext, keepLines, widow bool
	pageBreakBefore, numbered, rtl         bool
	indentStart, indentEnd, firstLine      layout.Length
	fill                                   string
	top, bottom, left, right, between      document.Border
	// joinsAbove and joinsBelow mark neighbours in one bordered group.
	joinsAbove, joinsBelow bool
	mark                   *layout.Style

	// refs are the references to footnotes and anchors the floating objects
	// the paragraph holds.
	refs []noteRef
	// refRuns says which of many refs each run holds.
	refRuns map[markup.Node][]int
	anchors []*anchor
	frame   *frameProps
	// endnote marks a paragraph of an endnote, separator the one above notes.
	endnote   bool
	separator DecorationKind

	// The lines at cachedWidth, kept while the paragraph is tried on a page.
	cached      []frag
	cachedWidth layout.Length
}

func (*paraBlock) isBlock() {}

type builder struct {
	// failed is the first error of a paragraph shaped as it was placed, and
	// fontFound says that there is a font to shape with.
	failed    error
	fontFound bool
	// inlineText is the laid out text of the inline text boxes.
	inlineText   map[markup.Node]*Float
	ctx          context.Context
	doc          *document.Document
	setter       textset.Setter
	fonts        *layout.Fonts
	mathSettings equation.Settings
	settings     document.LayoutSettings
	interval     layout.Length
	styles       map[document.RunFormat]*layout.Style
	notes        map[string]bool
	subs         map[string]layout.Substitution
	stories      map[storyKey]*story
	a            *analysis
	// prev holds the values of the pass before, used those this pass took.
	prev map[factKey]string
	used map[factKey]assumption
	// marks numbers the note references, refRuns holds the run of each and
	// shown says which endnotes are placed.
	marks     []string
	refRuns   []markup.Node
	shown     []bool
	noteCache map[noteKey][]frag

	// What is being read: the section of the body, a header or footer, a note
	// or a text box. dynamic says that a value was used that differs from page
	// to page or pass to pass.
	section  int
	header   *headerContext
	inNote   *noteInfo
	boxDepth int
	// holds are the runs inside text boxes that hold boxes themselves.
	holds   map[markup.Node]bool
	dynamic bool
	// para is the paragraph being read and block the one being made.
	para  document.Paragraph
	block *paraBlock

	// fields are the complex fields that are open, and simple the last simple
	// field met.
	fields []*openField
	// shownRuns is the run each computed field is shown in.
	shownRuns   map[markup.Node]markup.Node
	wanted      map[markup.Node]bool
	simple      markup.Node
	simpleField openField

	// skipping is the field being replaced by what was built for it, skipItem
	// the element up to which its last paragraph is passed over.
	skipping *rebuild
	skipItem markup.Node
}

// headerContext is the page a header or footer is read for.
type headerContext struct {
	printed int
	text    string
	section int
	// page is the index of the page.
	page int
}

// inBody reports that what is read is content of the body.
func (b *builder) inBody() bool { return b.header == nil && b.inNote == nil && b.boxDepth == 0 }

func (b *builder) note(code string) { b.notes[code] = true }

func (b *builder) hold(run markup.Node) {
	if b.holds == nil {
		b.holds = map[markup.Node]bool{}
	}
	b.holds[run] = true
}

func (p *paraBlock) text() *layout.Shaped {
	if p.shaped == nil {
		s, err := p.b.shape(p.in)
		if err != nil {
			// The layout fails; an empty paragraph stands in until it has.
			p.b.failed = cmp.Or(p.b.failed, err)
			if s, err = p.b.shape(layout.Paragraph{Mark: p.in.Mark}); err != nil {
				s = &layout.Shaped{}
			}
		}
		p.shaped = s
	}
	return p.shaped
}

// release drops what a placed paragraph can make again.
func (p *paraBlock) release() {
	if p.b != nil && p.shaped != nil {
		// A long paragraph finds substitutes as its lines are made.
		p.b.substituted(p.shaped)
		p.shaped = nil
	}
	p.cached = nil
}

func (b *builder) substituted(s *layout.Shaped) {
	for _, sub := range s.Substitutions() {
		if _, ok := b.subs[sub.Requested]; !ok {
			b.subs[sub.Requested] = sub
		}
	}
}

func (b *builder) shape(p layout.Paragraph) (*layout.Shaped, error) {
	s, err := b.setter.Shape(p)
	if err != nil {
		return nil, err
	}
	b.substituted(s)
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

func (b *builder) style(f document.RunFormat) *layout.Style {
	if s, ok := b.styles[f]; ok {
		return s
	}
	s := &layout.Style{
		Font: f.ASCII, HighFont: f.HighANSI, EastAsiaFont: f.EastAsia, ComplexFont: f.ComplexScript,
		EastAsiaHint: f.FontHint == "eastAsia",
		Size:         layout.Length(max(0, min(f.Size, 3276))) * halfPoint, SizeComplex: layout.Length(max(0, min(f.SizeComplex, 3276))) * halfPoint,
		Bold: f.Bold, Italic: f.Italic, BoldComplex: f.BoldComplex, ItalicComplex: f.ItalicComplex,
		Complex: f.Complex || f.RightToLeft, Caps: f.Caps, SmallCaps: f.SmallCaps,
		LetterSpacing: twips(f.Spacing), Scale: f.Scale,
		Raise:       layout.Length(max(-3168, min(f.Position, 3168))) * halfPoint,
		Superscript: f.VerticalAlign == document.Superscript, Subscript: f.VerticalAlign == document.Subscript,
		Kern: layout.Length(max(0, min(f.Kern, 3276))) * halfPoint, Language: f.Language,
		Color: rgb(f.Color), UnderlineColor: rgb(f.UnderlineColor), Fill: rgb(f.Fill),
		Underline: f.Underline, Highlight: highlights[f.Highlight],
		Strike: f.Strike, DoubleStrike: f.DoubleStrike,
	}
	b.styles[f] = s
	return s
}

// symbol sets text in a symbol font, or in Unicode when the font is not in the
// set.
func (b *builder) symbol(text, font string, style *layout.Style) (string, *layout.Style) {
	text, font = b.setter.Symbol(text, font)
	if font == "" {
		return text, style
	}
	s := *style
	s.Font, s.HighFont, s.EastAsiaFont, s.ComplexFont = font, font, font, font
	return text, &s
}

// spans reads the content of a paragraph. pos counts the positions of the
// paragraph as document.Position does.
func (b *builder) spans(p document.Paragraph, out []layout.Span) []layout.Span {
	pos := 0
	// show adds the text a computed field shows, formatted as the run it
	// takes the place of.
	show := func(f *openField, run document.Run, at int) {
		if f.done || run.IsZero() {
			return
		}
		if format := run.Format(); !format.Hidden {
			f.done = true
			b.shownRuns[f.id], b.wanted[run.Node()] = run.Node(), true
			for _, id := range f.inner {
				b.shownRuns[id] = run.Node()
			}
			if f.value != "" {
				text, style := f.value, b.style(format)
				if f.font != "" {
					text, style = b.symbol(text, f.font, style)
				}
				out = append(out, layout.Span{Text: text, Style: style, Source: run, Start: at})
			}
		}
	}
	unfinished := func(f *openField) bool { return !f.separated }
	replaced := func(f *openField) bool { return !f.separated || f.has }
	// Nothing is computed inside a result that is not shown. A field in the
	// code of another is computed, since the other may read it.
	hidden := func(f *openField) bool { return f.separated && f.has }
	for run, it := range p.Items() {
		at := pos
		pos += it.Len()
		if !b.skipItem.IsZero() {
			if it.Node() == b.skipItem {
				b.skipItem = markup.Node{}
			}
			continue
		}
		switch it.Kind {
		case document.FieldBeginItem:
			if len(b.fields) < maxFields {
				b.fields = append(b.fields, &openField{id: it.Node(), locked: fieldLocked(it.Node())})
			}
			continue
		case document.FieldInstructionItem:
			if n := len(b.fields); n > 0 && !b.fields[n-1].separated && b.fields[n-1].instr.Len() < 1<<16 {
				b.fields[n-1].instr.WriteString(it.Text)
			}
			continue
		case document.FieldSeparateItem:
			if n := len(b.fields); n > 0 {
				f := b.fields[n-1]
				f.separated = true
				if !f.locked && !slices.ContainsFunc(b.fields[:n-1], hidden) {
					b.evaluate(f, f.instr.String(), p)
				}
			}
			continue
		case document.FieldEndItem:
			n := len(b.fields)
			if n == 0 {
				continue
			}
			f := b.fields[n-1]
			b.fields = b.fields[:n-1]
			if !slices.ContainsFunc(b.fields, hidden) {
				if !f.separated && !f.locked {
					b.evaluate(f, f.instr.String(), p)
				}
				if m := len(b.fields); m > 0 && !b.fields[m-1].separated {
					// Its result is part of the code of the field around it.
					outer := b.fields[m-1]
					v := f.value
					if !f.has {
						v = b.a.fields.Stored(f.id)
					}
					if outer.instr.Len()+len(v) <= maxInstruction && len(outer.inner) < maxNested {
						wordfield.Splice(&outer.instr, v)
					}
					outer.inner = append(append(outer.inner, f.id), f.inner...)
				} else if f.has && !slices.ContainsFunc(b.fields, replaced) {
					show(f, run, at)
				}
			}
			continue
		}
		if slices.ContainsFunc(b.fields, unfinished) {
			continue
		}
		if i := slices.IndexFunc(b.fields, replaced); i >= 0 {
			show(b.fields[i], run, at)
			continue
		}
		if simple := simpleField(run); !simple.IsZero() {
			f := &b.simpleField
			if simple != b.simple {
				b.simple, *f = simple, openField{id: simple}
				if !fieldLocked(simple) {
					instr, _ := simple.Attr(simple.NamespaceURI(), "instr")
					b.evaluate(f, instr, p)
				}
			}
			if f.has {
				show(f, run, at)
				continue
			}
		}
		if it.Kind == document.MathItem {
			out = b.math(p, it.Node(), at, out)
			continue
		}
		if run.IsZero() {
			continue
		}
		format := run.Format()
		if format.Hidden {
			if it.Kind == document.TextItem && strings.TrimSpace(it.Text) != "" {
				b.note("layout.hidden-text")
			}
			continue
		}
		if format.Border.Visible() {
			b.note("layout.run-border-skipped")
		}
		sp := layout.Span{Style: b.style(format), Source: run, Start: at}
		switch it.Kind {
		case document.TextItem:
			sp.Text = it.Text
		case document.TabItem, document.PositionalTabItem:
			sp.Kind = layout.TabSpan
		case document.LineBreakItem:
			sp.Kind = layout.LineBreakSpan
		case document.PageBreakItem:
			sp.Kind = layout.PageBreakSpan
		case document.ColumnBreakItem:
			sp.Kind = layout.ColumnBreakSpan
		case document.NoBreakHyphenItem:
			sp.Text = "\u2011"
		case document.SoftHyphenItem:
			sp.Text = "\u00ad"
		case document.SymbolItem:
			sp.Text, sp.Style = b.symbol(it.Text, it.Font(), sp.Style)
		case document.DrawingItem:
			g, ok := it.Drawing()
			if !ok {
				b.note("layout.drawing-skipped")
				continue
			}
			// Nothing floats inside a text box or a note: a floating box there
			// is set in the line.
			holds := false
			for range it.TextBoxes() {
				holds = true
				break
			}
			if holds && b.boxDepth > 0 {
				b.hold(run.Node())
			}
			inLine := b.boxDepth > 0 || b.inNote != nil
			if g.Floating && inLine && holds && !g.Hidden {
				b.note("layout.nested-box-in-line")
			} else if g.Floating {
				if g.Hidden {
					continue
				}
				if b.block == nil || inLine {
					b.note("layout.drawing-skipped")
					continue
				}
				block := b.block
				a, err := b.drawingAnchor(g, at)
				if err != nil {
					b.note("layout.drawing-skipped")
					continue
				}
				block.anchors = append(block.anchors, a)
				continue
			}
			sp.Kind = layout.ObjectSpan
			sp.Width = layout.Length(max(0, min(g.Width, 1<<36))) * emu
			sp.Height = layout.Length(max(0, min(g.Height, 1<<36))) * emu
			b.inlineBox(g, at)
		case document.VMLItem:
			if b.block == nil {
				b.note("layout.drawing-skipped")
				continue
			}
			if b.boxDepth > 0 {
				for range it.TextBoxes() {
					b.hold(run.Node())
					break
				}
			}
			block := b.block
			anchors, inline, err := b.vml(it.Node(), at, b.boxDepth > 0 || b.inNote != nil)
			if err != nil || len(anchors) == 0 && inline == (point{}) {
				b.note("layout.drawing-skipped")
				continue
			}
			block.anchors = append(block.anchors, anchors...)
			if inline == (point{}) {
				continue
			}
			sp.Kind, sp.Width, sp.Height = layout.ObjectSpan, inline.x, inline.y
		case document.FootnoteReferenceItem, document.EndnoteReferenceItem:
			info := b.a.byRef[it.Node()]
			if info == nil || !b.inBody() || b.block == nil {
				continue
			}
			b.refRuns[info.index], b.wanted[run.Node()] = run.Node(), true
			if info.custom {
				// The mark is the text after the reference.
				b.block.refs = append(b.block.refs, noteRef{info, run.Node(), at + 1})
				continue
			}
			b.block.refs = append(b.block.refs, noteRef{info, run.Node(), at})
			sp.Text = b.noteMark(info)
		case document.NoteMarkItem:
			if b.inNote == nil || b.inNote.custom {
				continue
			}
			sp.Text = b.noteMark(b.inNote)
		case document.PageNumberItem:
			b.shownRuns[it.Node()], b.wanted[run.Node()] = run.Node(), true
			sp.Text = b.pageField(it.Node(), document.FieldCode{})
		default:
			continue
		}
		out = append(out, sp)
	}
	return out
}

// autoSpacing is the space Word puts for automatic spacing.
const autoSpacing = 14 * layout.Point

// paragraph makes a block of one paragraph, or of several whose paragraph marks
// are tracked deletions. The formatting is that of the last, whose mark stays.
func (b *builder) paragraph(parts []document.Paragraph, pitch layout.Length) (*paraBlock, error) {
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
	in := layout.Paragraph{
		Mark: mark, RightToLeft: f.RightToLeft,
		IndentStart: pb.indentStart, IndentEnd: pb.indentEnd, FirstLine: pb.firstLine,
		TabInterval: b.interval, BreakAnywhere: !f.WordWrap,
		NoExpandBeforeBreak: b.settings.NoExpandBeforeBreak,
		TabsWithinWidth:     b.settings.CompatibilityMode >= 15,
		OfficeBrackets:      true,
	}
	if f.SnapToGrid {
		in.GridPitch = pitch
	}
	outer, outerPara := b.block, b.para
	b.block = pb
	for _, part := range parts {
		b.para = part
		in.Spans = b.spans(part, in.Spans)
	}
	b.block, b.para = outer, outerPara
	in.Spans = textset.SplitDisplayMath(in.Spans)
	if b.inBody() {
		pb.frame = b.frameOf(p, f.StyleID)
	}
	switch f.Alignment {
	case document.AlignCenter:
		in.Align = layout.AlignCenter
	case document.AlignEnd:
		in.Align = layout.AlignEnd
	case document.AlignJustify, document.AlignLowKashida, document.AlignMediumKashida, document.AlignHighKashida:
		in.Align = layout.AlignJustify
	case document.AlignDistribute, document.AlignThaiDistribute:
		in.Align = layout.AlignDistribute
	}
	switch v := f.LineSpacing.Value; f.LineSpacing.Rule {
	case document.LineAtLeast:
		in.Spacing = layout.LineSpacing{Rule: layout.SpacingAtLeast, Height: max(0, twips(document.Twips(v)))}
	case document.LineExactly:
		in.Spacing = layout.LineSpacing{Rule: layout.SpacingExactly, Height: max(0, twips(document.Twips(v)))}
	default:
		in.Spacing = layout.LineSpacing{Multiple: int(max(0, v))}
	}
	for _, t := range f.Tabs {
		tab := layout.Tab{Position: twips(t.Position), Leader: t.Leader}
		switch t.Alignment {
		case "center":
			tab.Kind = layout.TabCenter
		case "end", "right":
			tab.Kind = layout.TabEnd
		case "decimal":
			tab.Kind = layout.TabDecimal
		case "bar":
			tab.Kind = layout.TabBar
		case "clear":
			in.Tabs = slices.DeleteFunc(in.Tabs, func(o layout.Tab) bool { return o.Position == tab.Position })
			continue
		}
		if len(in.Tabs) < 256 {
			in.Tabs = append(in.Tabs, tab)
		}
	}
	if l, ok := p.ListLabel(); ok && l.Text != "" && !l.Run.Hidden {
		label := &layout.Label{Text: l.Text, Style: b.style(l.Run)}
		if l.Format == "bullet" {
			label.Text, label.Style = b.symbol(l.Text, label.Style.Font, label.Style)
		}
		switch l.Justification {
		case document.AlignCenter:
			label.Align = layout.AlignCenter
		case document.AlignEnd:
			label.Align = layout.AlignEnd
		}
		switch l.Suffix {
		case "space":
			label.Suffix = layout.SuffixSpace
		case "nothing":
			label.Suffix = layout.SuffixNothing
		}
		in.Label = label
	}
	// A paragraph hidden with its mark takes no room.
	if mf := p.MarkFormat(); mf.Hidden && len(in.Spans) == 0 && len(pb.anchors) == 0 {
		return nil, nil
	}
	// A paragraph is shaped when it is placed; that there is a font to shape
	// with is found out here.
	if !b.fontFound {
		if _, err := b.shape(layout.Paragraph{Mark: in.Mark}); err != nil {
			return nil, err
		}
		b.fontFound = true
	}
	pb.in, pb.b = in, b
	return pb, nil
}

// maxTableDepth bounds tables inside tables.
const maxTableDepth = 16

// blocks reads the content of a story or a cell. pitch is that of the document
// grid, 0 for none.
func (b *builder) blocks(blocks []document.Block, pitch layout.Length, depth int) ([]block, error) {
	var out []block
	var joined []document.Paragraph
	for i, bl := range blocks {
		if err := b.ctx.Err(); err != nil {
			return nil, err
		}
		if b.skipping != nil && depth == 0 && b.inBody() {
			// Pass over what a built field replaces.
			if p, ok := bl.(document.Paragraph); !ok || p.Node() != b.skipping.end {
				continue
			}
			r := b.skipping
			b.skipping = nil
			if !r.tail {
				continue
			}
			b.skipItem = r.endItem
		}
		if p, ok := bl.(document.Paragraph); ok && depth == 0 && b.inBody() {
			if r := b.a.rebuild[p.Node()]; r != nil && len(joined) == 0 {
				built, err := b.generated(r)
				if err != nil {
					return nil, err
				}
				for _, g := range built {
					pb, err := b.paragraph([]document.Paragraph{g}, pitch)
					if err != nil {
						return nil, err
					}
					if pb != nil {
						out = append(out, pb)
					}
				}
				if len(built) > 0 {
					if r.start != r.end {
						b.skipping = r
						continue
					}
					if !r.tail {
						continue
					}
					b.skipItem = r.endItem
				}
			}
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
