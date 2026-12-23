package document

import (
	"reflect"

	"recursiveai.org/go/onedocument/markup"
)

// RunFormat is the formatting of a run as it results from the whole style
// hierarchy. Theme fonts and colours are resolved to names and values.
type RunFormat struct {
	StyleID string

	// The typefaces for ASCII, other high ANSI, East Asian and complex script
	// characters; "" where the document names none, which Word shows in Times
	// New Roman.
	ASCII, HighANSI, EastAsia, ComplexScript string
	FontHint                                 string

	Bold, BoldComplex, Italic, ItalicComplex                     bool
	Caps, SmallCaps, Strike, DoubleStrike                        bool
	Outline, Shadow, Emboss, Imprint                             bool
	Hidden, WebHidden, SpecHidden, NoProof, RightToLeft, Complex bool

	// Size and SizeComplex are 0 where the document sets none, which Word
	// shows at 10 points.
	Size, SizeComplex HalfPoints
	// Color is Auto where nothing sets it.
	Color Color
	// Underline is the line style, "" for none.
	Underline      string
	UnderlineColor Color
	Highlight      string
	// Fill is the shading colour behind the text, "" for none.
	Fill          Color
	Border        Border
	VerticalAlign VertAlign
	Position      HalfPoints
	Spacing       Twips
	Scale         int // percent; 100 where nothing sets it
	Kern          HalfPoints
	Emphasis      string

	Language, LanguageEastAsia, LanguageBidi string
}

// ParagraphFormat is the formatting of a paragraph as it results from the
// whole style hierarchy. It is shared: do not modify what it holds.
type ParagraphFormat struct {
	// StyleID is the id of the paragraph style in effect.
	StyleID   string
	Alignment Alignment

	IndentStart, IndentEnd Twips
	// FirstLineIndent is added to the start indent on the first line; it is
	// negative for a hanging indent.
	FirstLineIndent Twips

	SpaceBefore, SpaceAfter Twips
	AutoBefore, AutoAfter   bool
	// LineSpacing is a multiple of 240 where nothing sets it.
	LineSpacing LineSpacing

	KeepNext, KeepLines, PageBreakBefore bool
	// WidowControl is on where nothing turns it off.
	WidowControl, ContextualSpacing, SuppressLineNumbers, SuppressHyphen bool
	RightToLeft, MirrorIndents                                           bool
	// SnapToGrid and WordWrap are on where nothing turns them off.
	SnapToGrid, WordWrap bool

	// OutlineLevel is 0 to 8, or 9 for body text.
	OutlineLevel int
	// NumID is the list the paragraph belongs to, 0 for none, and Level its
	// level.
	NumID, Level int
	Tabs         []TabStop
	// Borders not drawn have a Style that is not [Border.Visible].
	BorderTop, BorderLeft, BorderBottom, BorderRight, BorderBetween, BorderBar Border
	// Fill is the shading colour behind the paragraph, "" for none.
	Fill Color
}

// Format returns the resolved formatting of the paragraph. The result is cached
// until the document is edited.
func (p Paragraph) Format() ParagraphFormat { return *p.format() }

func (p Paragraph) format() *ParagraphFormat {
	c := p.d.current()
	return c.paras.get(p.node, func() *ParagraphFormat { return c.shared(p.resolve()) })
}

// paraShape picks the format that one is worth comparing with.
type paraShape struct {
	style                       string
	alignment                   Alignment
	start, first, before, after Twips
	numID, level                int
}

// shared returns a copy of f already held, where there is one. A format with tab
// stops keeps its own: a caller may write to the slice it is given.
func (c *cache) shared(f *ParagraphFormat) *ParagraphFormat {
	if f.Tabs != nil {
		return f
	}
	key := paraShape{f.StyleID, f.Alignment, f.IndentStart, f.FirstLineIndent, f.SpaceBefore, f.SpaceAfter, f.NumID, f.Level}
	if first := c.shapes.get(key, func() *ParagraphFormat { return f }); reflect.DeepEqual(first, f) {
		return first
	}
	return f
}

// styled returns the style in effect and the list the paragraph is in.
func (p Paragraph) styled(direct *ParagraphProperties) (style *styleDef, numID, level int, fromStyle bool) {
	style = p.d.styleRef(direct.Style.Value, ParagraphStyle)
	c := p.d.chainOf(style)
	numID, named := direct.NumID.Get()
	if !named {
		numID, fromStyle = c.para.NumID.Get()
	}
	if numID == 0 {
		return style, 0, 0, fromStyle
	}
	level, ok := direct.Level.Get()
	if !ok {
		level, ok = c.para.Level.Get()
	}
	if !ok && style != nil {
		level, _ = p.d.lists().levelOfStyle(numID, style.id)
	}
	return style, numID, level, fromStyle
}

// properties merges the paragraph properties of every level of the hierarchy,
// lowest first.
func (p Paragraph) properties(direct *ParagraphProperties) (merged ParagraphProperties, style *styleDef, numID, level int) {
	sheet := p.d.sheet()
	style, numID, level, fromStyle := p.styled(direct)
	merged.overlay(&sheet.docPara)
	if t := p.tableLayers(); t != nil {
		merged.overlay(&t.para)
	}
	var list *ParagraphProperties
	if numID != 0 {
		if lv := p.d.lists().level(numID, level); lv != nil {
			list = &lv.Paragraph
		}
	}
	if list != nil && fromStyle {
		merged.overlay(list)
	}
	merged.overlay(&p.d.chainOf(style).para)
	if list != nil && !fromStyle {
		merged.overlay(list)
	}
	merged.overlay(direct)
	return merged, style, numID, level
}

func (p Paragraph) resolve() *ParagraphFormat {
	direct := p.Direct()
	m, style, numID, level := p.properties(&direct)
	sheet := p.d.sheet()
	theme := p.d.colors()
	f := &ParagraphFormat{
		Alignment:   m.Alignment.Value,
		IndentStart: m.IndentStart.Value, IndentEnd: m.IndentEnd.Value, FirstLineIndent: m.FirstLine.Value,
		SpaceBefore: m.SpaceBefore.Value, SpaceAfter: m.SpaceAfter.Value, AutoBefore: m.AutoBefore.Value, AutoAfter: m.AutoAfter.Value,
		LineSpacing: m.LineSpacing.Or(LineSpacing{Value: 240}),
		KeepNext:    m.KeepNext.Value, KeepLines: m.KeepLines.Value, PageBreakBefore: m.PageBreakBefore.Value,
		WidowControl: m.WidowControl.Or(true), ContextualSpacing: m.ContextualSpacing.Value,
		SuppressLineNumbers: m.SuppressLineNumbers.Value, SuppressHyphen: m.SuppressHyphen.Value,
		RightToLeft: m.RightToLeft.Value, MirrorIndents: m.MirrorIndents.Value,
		SnapToGrid: m.SnapToGrid.Or(true), WordWrap: m.WordWrap.Or(true),
		OutlineLevel: m.OutlineLevel.Or(9), NumID: numID, Level: level,
		Tabs: m.Tabs,
	}
	if m.Hanging.Set {
		f.FirstLineIndent = -m.Hanging.Value
	}
	if style != nil {
		f.StyleID = style.id
	}
	// Word gives a document with no paragraph defaults 8 points after and
	// lines of 278/240, the defaults of the styles it makes itself.
	if !sheet.hasDocPara {
		if !m.SpaceAfter.Set {
			f.SpaceAfter = 160
		}
		if !m.LineSpacing.Set {
			f.LineSpacing.Value = 278
		}
	}
	for i, dst := range []*Border{&f.BorderTop, &f.BorderLeft, &f.BorderBottom, &f.BorderRight, &f.BorderBetween, &f.BorderBar} {
		*dst = m.Borders.sides()[i].Value
		dst.Color.Value = theme.color(dst.Color)
	}
	if s, ok := m.Shading.Get(); ok {
		f.Fill = fill(theme, s)
	}
	return f
}

// fill is the colour a shading shows behind text.
func fill(th *theme, s Shading) Color {
	c := th.color(s.Fill)
	if s.Pattern == "solid" {
		c = th.color(s.Color)
	}
	if c == Auto {
		return ""
	}
	return c
}

func (d *Document) colors() *theme { return d.current().theme.get(struct{}{}, d.loadTheme) }

// Format returns the resolved formatting of the run. The result is cached until
// the document is edited.
func (r Run) Format() RunFormat {
	c := r.p.d.current()
	return *c.runs.get(r.node, func() *RunFormat {
		direct := r.Direct()
		f := r.p.runFormat(&direct)
		return c.formats.get(*f, func() *RunFormat { return f })
	})
}

// MarkFormat returns the resolved formatting of the paragraph mark, which gives
// an empty paragraph its height.
func (p Paragraph) MarkFormat() RunFormat {
	direct := parseRunProperties(child(p.pPr(), "rPr"))
	return *p.runFormat(&direct)
}

// runFormat resolves run properties stated directly on content of p.
func (p Paragraph) runFormat(direct *RunProperties) *RunFormat {
	d := p.d
	sheet := d.sheet()
	f := p.format()
	para := &d.chainOf(sheet.byID[f.StyleID]).run
	charStyle := d.styleRef(direct.Style.Value, CharacterStyle)
	char := &d.chainOf(charStyle).run
	var table *RunProperties
	if t := p.tableLayers(); t != nil {
		table = &t.run
	} else {
		table = &noStyle.run
	}

	var m RunProperties
	m.overlay(&sheet.docRun)
	m.overlay(table)
	m.overlay(para)
	m.overlay(char)
	// Toggle properties set by styles combine by exclusive or, and the document
	// default counts only where no style speaks (ECMA-376 Part 1, 17.7.3). If
	// the default is on, Word counts the levels that turn the property off and
	// keeps it on when their number is even ([MS-OI29500] 2.1.230).
	defaults := sheet.docRun.toggles()
	out := m.toggles()
	levels := [3][12]*Opt[bool]{table.toggles(), para.toggles(), char.toggles()}
	for i := range out {
		set, on, offs := false, false, 0
		for _, l := range levels {
			if l[i].Set {
				set, on = true, on != l[i].Value
				if !l[i].Value {
					offs++
				}
			}
		}
		if set {
			if defaults[i].Value {
				on = offs%2 == 0
			}
			*out[i] = Set(on)
		}
	}
	m.overlay(direct)
	rf := d.formatRun(&m)
	if charStyle != nil {
		rf.StyleID = charStyle.id
	}
	return rf
}

// formatRun turns merged properties into a format.
func (d *Document) formatRun(m *RunProperties) *RunFormat {
	th := d.colors()
	f := &RunFormat{
		ASCII: th.font(m.ASCII), HighANSI: th.font(m.HighANSI), EastAsia: th.font(m.EastAsia), ComplexScript: th.font(m.ComplexScript),
		FontHint: m.FontHint.Value,
		Bold:     m.Bold.Value, BoldComplex: m.BoldComplex.Value, Italic: m.Italic.Value, ItalicComplex: m.ItalicComplex.Value,
		Caps: m.Caps.Value, SmallCaps: m.SmallCaps.Value, Strike: m.Strike.Value, DoubleStrike: m.DoubleStrike.Value,
		Outline: m.Outline.Value, Shadow: m.Shadow.Value, Emboss: m.Emboss.Value, Imprint: m.Imprint.Value,
		Hidden: m.Hidden.Value, WebHidden: m.WebHidden.Value, SpecHidden: m.SpecHidden.Value, NoProof: m.NoProof.Value,
		RightToLeft: m.RightToLeft.Value, Complex: m.Complex.Value,
		Size: m.Size.Value, SizeComplex: m.SizeComplex.Value,
		Color:     Auto,
		Highlight: m.Highlight.Value, VerticalAlign: m.VerticalAlign.Value, Position: m.Position.Value, Spacing: m.Spacing.Value,
		Scale: m.Scale.Or(100), Kern: m.Kern.Value, Emphasis: m.Emphasis.Value,
		Language: m.Language.Value, LanguageEastAsia: m.LanguageEastAsia.Value, LanguageBidi: m.LanguageBidi.Value,
	}
	if c, ok := m.Color.Get(); ok {
		f.Color = th.color(c)
	}
	if u, ok := m.Underline.Get(); ok && u.Style != "none" {
		f.Underline = u.Style
		f.UnderlineColor = th.color(u.Color)
	}
	if f.Highlight == "none" {
		f.Highlight = ""
	}
	if s, ok := m.Shading.Get(); ok {
		f.Fill = fill(th, s)
	}
	if b, ok := m.Border.Get(); ok {
		f.Border = b
		f.Border.Color.Value = th.color(b.Color)
	}
	return f
}

// tableLayers returns what the table style says about the content of the cell
// that holds p, or nil outside tables.
func (p Paragraph) tableLayers() *chain {
	for n := p.node.Parent(); n.Kind() == markup.ElementNode; n = n.Parent() {
		switch wName(n) {
		case "tc":
			return p.d.cellLayers(n)
		case "txbxContent", "body", "hdr", "ftr", "footnote", "endnote", "comment":
			return nil
		}
	}
	return nil
}
