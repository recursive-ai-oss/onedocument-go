package drawing

import (
	"slices"

	"recursiveai.org/go/onedocument/markup"
)

// Hyperlink is a:hlinkClick or a:hlinkMouseOver.
type Hyperlink struct {
	ID      string // the relationship id of the target, or ""
	Action  string // such as "ppaction://hlinksldjump"
	Tooltip string
}

// RunProperties is the formatting of a run of text: a:rPr, a:defRPr or
// a:endParaRPr.
type RunProperties struct {
	Size           Opt[TextPoints]
	Bold, Italic   Opt[bool]
	Underline      Opt[string] // ST_TextUnderlineType, such as "sng"
	Strike         Opt[string] // "noStrike", "sngStrike", "dblStrike"
	Caps           Opt[string] // "none", "small", "all"
	Spacing        Opt[TextPoints]
	Kerning        Opt[TextPoints] // kern from this size up
	Baseline       Opt[Percentage] // positive raises the run
	Language       Opt[string]
	Latin          Opt[TextFont]
	EastAsian      Opt[TextFont]
	ComplexScript  Opt[TextFont]
	Symbol         Opt[TextFont]
	Fill           Fill
	Outline        Line
	Effects        Effects
	Highlight      Color
	UnderlineColor Color // a:uFill; unset when the underline follows the text
	RightToLeft    Opt[bool]
	Link           Opt[Hyperlink]
}

// parseTextPoint reads ST_TextPoint: hundredths of a point, or a measure.
func parseTextPoint(s string) (TextPoints, bool) {
	if v, ok := parseInt32[TextPoints](s); ok {
		return v, true
	}
	e, ok := parseEMU(s)
	return TextPoints(max(-400000, min(400000, e/127))), ok
}

// ParseRunProperties reads an element of run properties; the zero node gives
// the zero value.
func ParseRunProperties(n markup.Node) RunProperties {
	p := RunProperties{
		Size: pointsAttr(n, "sz"), Bold: boolAttr(n, "b"), Italic: boolAttr(n, "i"),
		Underline: str(n, "u"), Strike: str(n, "strike"), Caps: str(n, "cap"),
		Spacing: optAttr(n, "spc", parseTextPoint), Kerning: pointsAttr(n, "kern"), Baseline: pctAttr(n, "baseline"),
		Language: str(n, "lang"),
		Latin:    textFont(dml(n, "latin")), EastAsian: textFont(dml(n, "ea")),
		ComplexScript: textFont(dml(n, "cs")), Symbol: textFont(dml(n, "sym")),
		Fill: fillIn(n), Outline: ParseLine(dml(n, "ln")), Effects: effectsIn(n),
		Highlight: colorIn(dml(n, "highlight")),
	}
	if u := dml(n, "uFill"); !u.IsZero() {
		p.UnderlineColor = fillIn(u).Color
	}
	if r := dml(n, "rtl"); !r.IsZero() {
		p.RightToLeft = Some(boolAttr(r, "val").Or(true))
	}
	if h := dml(n, "hlinkClick"); !h.IsZero() {
		p.Link = Some(Hyperlink{relAttr(h, "id"), attr(h, "action"), attr(h, "tooltip")})
	}
	return p
}

// Inherit returns p with its unset properties taken from base.
func (p RunProperties) Inherit(base RunProperties) RunProperties {
	inherit(&p.Size, base.Size)
	inherit(&p.Bold, base.Bold)
	inherit(&p.Italic, base.Italic)
	inherit(&p.Underline, base.Underline)
	inherit(&p.Strike, base.Strike)
	inherit(&p.Caps, base.Caps)
	inherit(&p.Spacing, base.Spacing)
	inherit(&p.Kerning, base.Kerning)
	inherit(&p.Baseline, base.Baseline)
	inherit(&p.Language, base.Language)
	inherit(&p.Latin, base.Latin)
	inherit(&p.EastAsian, base.EastAsian)
	inherit(&p.ComplexScript, base.ComplexScript)
	inherit(&p.Symbol, base.Symbol)
	inherit(&p.RightToLeft, base.RightToLeft)
	inherit(&p.Link, base.Link)
	if p.Fill.Kind == FillUnset {
		p.Fill = base.Fill
	}
	p.Outline = p.Outline.Inherit(base.Outline)
	if !p.Effects.Set {
		p.Effects = base.Effects
	}
	if !p.Highlight.IsSet() {
		p.Highlight = base.Highlight
	}
	if !p.UnderlineColor.IsSet() {
		p.UnderlineColor = base.UnderlineColor
	}
	return p
}

// runAttrs and runSlots are what [TextRun.SetProperties] owns.
var runSlots = slots{"ln", fillNames, "effectLst effectDag", "highlight", "uLnTx uLn", "uFillTx uFill",
	"latin", "ea", "cs", "sym", "hlinkClick", "hlinkMouseOver", "rtl"}

func (p RunProperties) attrs() []string {
	baseline := ""
	if p.Baseline.Set {
		baseline = itoa(p.Baseline.Value)
	}
	return []string{"lang", p.Language.Value, "sz", optItoa(p.Size), "b", optBool(p.Bold), "i", optBool(p.Italic),
		"u", p.Underline.Value, "strike", p.Strike.Value, "kern", optItoa(p.Kerning), "cap", p.Caps.Value,
		"spc", optItoa(p.Spacing), "baseline", baseline}
}

// elements returns the children that the value stands for, one for each place
// of runSlots; a place it does not model is "".
func (p RunProperties) elements() (parts [13]string) {
	if !p.Outline.isZero() {
		parts[0] = p.Outline.XML()
	}
	parts[1], parts[2] = p.Fill.XML(), p.Effects.XML()
	if p.Highlight.IsSet() {
		parts[3] = "<a:highlight>" + p.Highlight.XML() + "</a:highlight>"
	}
	if p.UnderlineColor.IsSet() {
		parts[5] = "<a:uFill>" + Solid(p.UnderlineColor).XML() + "</a:uFill>"
	}
	for i, f := range []Opt[TextFont]{p.Latin, p.EastAsian, p.ComplexScript, p.Symbol} {
		var w xw
		w.font(runSlots[6+i], f)
		parts[6+i] = w.String()
	}
	if p.Link.Set {
		var w xw
		h := p.Link.Value
		w.start("hlinkClick")
		w.attr("r:id", h.ID)
		if h.Action != "" {
			w.attr("action", h.Action)
		}
		if h.Tooltip != "" {
			w.attr("tooltip", h.Tooltip)
		}
		w.end()
		parts[10] = w.String()
	}
	if p.RightToLeft.Set {
		parts[12] = `<a:rtl val="` + optBool(p.RightToLeft) + `"/>`
	}
	return parts
}

// write sets the properties on an element. Only what differs from what the
// element says now is rewritten.
func (p RunProperties) write(n markup.Node) error {
	was := ParseRunProperties(n)
	if err := setChanged(n, was.attrs(), p.attrs()); err != nil {
		return err
	}
	old := was.elements()
	for i, frag := range p.elements() {
		if frag != old[i] {
			if err := runSlots.replace(n, i, frag); err != nil {
				return err
			}
		}
	}
	return nil
}

// Spacing is a line or paragraph spacing: a percentage of the line or a fixed
// distance.
type Spacing struct {
	Percent Percentage // used when Exact is false
	Points  TextPoints
	Exact   bool
}

// BulletKind says what marks a paragraph.
type BulletKind uint8

// The bullets.
const (
	BulletNone BulletKind = iota
	BulletCharacter
	BulletNumber
	BulletPicture
)

// Bullet is the mark of a paragraph: a:buNone, a:buChar, a:buAutoNum or
// a:buBlip.
type Bullet struct {
	Kind    BulletKind
	Char    string // BulletCharacter
	Numbers string // BulletNumber: ST_TextAutonumberScheme, such as "arabicPeriod"
	StartAt Opt[int]
	Picture string // BulletPicture: relationship id
}

// BulletColor, BulletSize and BulletFont either follow the text of the
// paragraph or give their own.
type (
	BulletColor struct {
		FollowText bool
		Color      Color
	}
	BulletSize struct {
		FollowText bool
		Percent    Percentage // of the text size; 0 when Points is used
		Points     TextPoints
	}
	BulletFont struct {
		FollowText bool
		Font       TextFont
	}
)

// TabStop is one entry of a:tabLst.
type TabStop struct {
	Position EMU
	Align    string // "l", "ctr", "r", "dec"
}

// ParagraphProperties is the formatting of a paragraph: a:pPr, or a level of a
// list style.
type ParagraphProperties struct {
	// Level is the outline level, 0 to 8, which selects the level of each
	// list style that applies.
	Level          Opt[int]
	Align          Opt[string] // "l", "ctr", "r", "just", "justLow", "dist", "thaiDist"
	MarginLeft     Opt[EMU]
	MarginRight    Opt[EMU]
	Indent         Opt[EMU] // of the first line; negative hangs
	DefaultTabSize Opt[EMU]
	RightToLeft    Opt[bool]
	EastAsianBreak Opt[bool]
	LatinBreak     Opt[bool]
	HangingPunct   Opt[bool]
	FontAlign      Opt[string]
	LineSpacing    Opt[Spacing]
	SpaceBefore    Opt[Spacing]
	SpaceAfter     Opt[Spacing]
	Bullet         Opt[Bullet]
	BulletColor    Opt[BulletColor]
	BulletSize     Opt[BulletSize]
	BulletFont     Opt[BulletFont]
	// Tabs is nil when no a:tabLst is written; an empty list clears the tabs.
	Tabs []TabStop
	// DefaultRun is the a:defRPr: the run formatting that runs of the
	// paragraph start from.
	DefaultRun RunProperties
}

const maxTabStops = 1000

func spacing(n markup.Node) Opt[Spacing] {
	if p := dml(n, "spcPct"); !p.IsZero() {
		v := pctAttr(p, "val")
		return Opt[Spacing]{Spacing{Percent: v.Value}, v.Set}
	}
	v := pointsAttr(dml(n, "spcPts"), "val")
	return Opt[Spacing]{Spacing{Points: v.Value, Exact: true}, v.Set}
}

// ParseParagraphProperties reads a:pPr or an a:lvlNpPr or a:defPPr element.
func ParseParagraphProperties(n markup.Node) ParagraphProperties {
	p := ParagraphProperties{
		Level: intAttr(n, "lvl"), Align: str(n, "algn"), MarginLeft: emuAttr(n, "marL"),
		MarginRight: emuAttr(n, "marR"), Indent: emuAttr(n, "indent"), DefaultTabSize: emuAttr(n, "defTabSz"),
		RightToLeft: boolAttr(n, "rtl"), EastAsianBreak: boolAttr(n, "eaLnBrk"), LatinBreak: boolAttr(n, "latinLnBrk"),
		HangingPunct: boolAttr(n, "hangingPunct"), FontAlign: str(n, "fontAlgn"),
		LineSpacing: spacing(dml(n, "lnSpc")), SpaceBefore: spacing(dml(n, "spcBef")), SpaceAfter: spacing(dml(n, "spcAft")),
		DefaultRun: ParseRunProperties(dml(n, "defRPr")),
	}
	for c := range consumer.Children(n) {
		switch dmlName(c) {
		case "buNone":
			p.Bullet = Some(Bullet{Kind: BulletNone})
		case "buChar":
			p.Bullet = Some(Bullet{Kind: BulletCharacter, Char: attr(c, "char")})
		case "buAutoNum":
			p.Bullet = Some(Bullet{Kind: BulletNumber, Numbers: attr(c, "type"), StartAt: intAttr(c, "startAt")})
		case "buBlip":
			p.Bullet = Some(Bullet{Kind: BulletPicture, Picture: relAttr(dml(c, "blip"), "embed")})
		case "buClrTx":
			p.BulletColor = Some(BulletColor{FollowText: true})
		case "buClr":
			p.BulletColor = Some(BulletColor{Color: colorIn(c)})
		case "buSzTx":
			p.BulletSize = Some(BulletSize{FollowText: true})
		case "buSzPct":
			p.BulletSize = Some(BulletSize{Percent: pctAttr(c, "val").Or(Percent100)})
		case "buSzPts":
			p.BulletSize = Some(BulletSize{Points: pointsAttr(c, "val").Value})
		case "buFontTx":
			p.BulletFont = Some(BulletFont{FollowText: true})
		case "buFont":
			p.BulletFont = Some(BulletFont{Font: textFont(c).Value})
		case "tabLst":
			p.Tabs = []TabStop{}
			for t := range c.Elements() {
				if dmlName(t) == "tab" && len(p.Tabs) < maxTabStops {
					p.Tabs = append(p.Tabs, TabStop{emuAttr(t, "pos").Value, str(t, "algn").Or("l")})
				}
			}
		}
	}
	return p
}

// Inherit returns p with its unset properties taken from base.
func (p ParagraphProperties) Inherit(base ParagraphProperties) ParagraphProperties {
	inherit(&p.Level, base.Level)
	inherit(&p.Align, base.Align)
	inherit(&p.MarginLeft, base.MarginLeft)
	inherit(&p.MarginRight, base.MarginRight)
	inherit(&p.Indent, base.Indent)
	inherit(&p.DefaultTabSize, base.DefaultTabSize)
	inherit(&p.RightToLeft, base.RightToLeft)
	inherit(&p.EastAsianBreak, base.EastAsianBreak)
	inherit(&p.LatinBreak, base.LatinBreak)
	inherit(&p.HangingPunct, base.HangingPunct)
	inherit(&p.FontAlign, base.FontAlign)
	inherit(&p.LineSpacing, base.LineSpacing)
	inherit(&p.SpaceBefore, base.SpaceBefore)
	inherit(&p.SpaceAfter, base.SpaceAfter)
	inherit(&p.Bullet, base.Bullet)
	inherit(&p.BulletColor, base.BulletColor)
	inherit(&p.BulletSize, base.BulletSize)
	inherit(&p.BulletFont, base.BulletFont)
	if p.Tabs == nil {
		p.Tabs = base.Tabs
	}
	p.DefaultRun = p.DefaultRun.Inherit(base.DefaultRun)
	return p
}

var paragraphSlots = slots{"lnSpc", "spcBef", "spcAft", "buClrTx buClr", "buSzTx buSzPct buSzPts",
	"buFontTx buFont", "buNone buAutoNum buChar buBlip", "tabLst", "defRPr"}

func (w *xw) spacing(name string, s Opt[Spacing]) {
	if !s.Set {
		return
	}
	w.start(name)
	if s.Value.Exact {
		w.leaf("spcPts", "val", itoa(s.Value.Points))
	} else {
		w.leaf("spcPct", "val", itoa(s.Value.Percent))
	}
	w.end()
}

func (p ParagraphProperties) attrs() []string {
	return []string{"marL", optItoa(p.MarginLeft), "marR", optItoa(p.MarginRight), "lvl", optItoa(p.Level),
		"indent", optItoa(p.Indent), "algn", p.Align.Value, "defTabSz", optItoa(p.DefaultTabSize),
		"rtl", optBool(p.RightToLeft), "eaLnBrk", optBool(p.EastAsianBreak), "fontAlgn", p.FontAlign.Value,
		"latinLnBrk", optBool(p.LatinBreak), "hangingPunct", optBool(p.HangingPunct)}
}

// elements returns the children that come before a:defRPr.
func (p ParagraphProperties) elements() (parts [8]string) {
	build := func(i int, f func(w *xw)) {
		var w xw
		f(&w)
		parts[i] = w.String()
	}
	build(0, func(w *xw) { w.spacing("lnSpc", p.LineSpacing) })
	build(1, func(w *xw) { w.spacing("spcBef", p.SpaceBefore) })
	build(2, func(w *xw) { w.spacing("spcAft", p.SpaceAfter) })
	build(3, func(w *xw) {
		switch c := p.BulletColor; {
		case !c.Set:
		case c.Value.FollowText:
			w.leaf("buClrTx")
		default:
			w.start("buClr")
			c.Value.Color.write(w)
			w.end()
		}
	})
	build(4, func(w *xw) {
		switch s := p.BulletSize; {
		case !s.Set:
		case s.Value.FollowText:
			w.leaf("buSzTx")
		case s.Value.Percent != 0:
			w.leaf("buSzPct", "val", itoa(s.Value.Percent))
		default:
			w.leaf("buSzPts", "val", itoa(s.Value.Points))
		}
	})
	build(5, func(w *xw) {
		switch f := p.BulletFont; {
		case !f.Set:
		case f.Value.FollowText:
			w.leaf("buFontTx")
		default:
			w.font("buFont", Some(f.Value.Font))
		}
	})
	build(6, func(w *xw) {
		if !p.Bullet.Set {
			return
		}
		switch b := p.Bullet.Value; b.Kind {
		case BulletNone:
			w.leaf("buNone")
		case BulletCharacter:
			w.leaf("buChar", "char", b.Char)
		case BulletNumber:
			w.leaf("buAutoNum", "type", b.Numbers, "startAt", optItoa(b.StartAt))
		case BulletPicture:
			w.start("buBlip")
			w.leaf("blip", "r:embed", b.Picture)
			w.end()
		}
	})
	build(7, func(w *xw) {
		if p.Tabs == nil {
			return
		}
		w.start("tabLst")
		for _, t := range p.Tabs {
			w.leaf("tab", "pos", itoa(t.Position), "algn", t.Align)
		}
		w.end()
	})
	return parts
}

func (p ParagraphProperties) write(n markup.Node) (err error) {
	was := ParseParagraphProperties(n)
	if err := setChanged(n, was.attrs(), p.attrs()); err != nil {
		return err
	}
	old := was.elements()
	for i, frag := range p.elements() {
		if frag != old[i] {
			if err := paragraphSlots.replace(n, i, frag); err != nil {
				return err
			}
		}
	}
	// defRPr is edited in place, so that its unmodelled content stays.
	def := dml(n, "defRPr")
	if def.IsZero() {
		if p.DefaultRun.isZero() {
			return nil
		}
		if def, err = paragraphSlots.ensure(n, 8, "defRPr"); err != nil {
			return err
		}
	}
	return p.DefaultRun.write(def)
}

func (p RunProperties) isZero() bool {
	return !p.Size.Set && !p.Bold.Set && !p.Italic.Set && !p.Underline.Set && !p.Strike.Set && !p.Caps.Set &&
		!p.Spacing.Set && !p.Kerning.Set && !p.Baseline.Set && !p.Language.Set && !p.Latin.Set &&
		!p.EastAsian.Set && !p.ComplexScript.Set && !p.Symbol.Set && p.Fill.Kind == FillUnset &&
		p.Outline.isZero() && !p.Effects.Set && !p.Highlight.IsSet() && !p.UnderlineColor.IsSet() &&
		!p.RightToLeft.Set && !p.Link.Set
}

// ListStyle is a list style: defaults and nine levels of paragraph
// properties. a:lstStyle, p:titleStyle, p:bodyStyle, p:otherStyle and
// p:defaultTextStyle all have this form.
type ListStyle struct {
	Default ParagraphProperties    // a:defPPr
	Levels  [9]ParagraphProperties // a:lvl1pPr to a:lvl9pPr
}

var levelNames = []string{"lvl1pPr", "lvl2pPr", "lvl3pPr", "lvl4pPr", "lvl5pPr", "lvl6pPr", "lvl7pPr",
	"lvl8pPr", "lvl9pPr"}

// ParseListStyle reads a list style element; the zero node gives an empty
// style.
func ParseListStyle(n markup.Node) ListStyle {
	var s ListStyle
	for c := range consumer.Children(n) {
		if name := dmlName(c); name == "defPPr" {
			s.Default = ParseParagraphProperties(c)
		} else if i := slices.Index(levelNames, name); i >= 0 {
			s.Levels[i] = ParseParagraphProperties(c)
		}
	}
	return s
}

var listSlots = slots{"defPPr", "lvl1pPr", "lvl2pPr", "lvl3pPr", "lvl4pPr", "lvl5pPr", "lvl6pPr", "lvl7pPr",
	"lvl8pPr", "lvl9pPr"}

// SetListLevel writes the properties of one level of a list style element,
// level 0 to 8, or of its defaults for level -1.
func SetListLevel(style markup.Node, level int, p ParagraphProperties) error {
	if style.IsZero() || level < -1 || level > 8 {
		return errNoNode
	}
	n, err := listSlots.ensure(style, level+1, listSlots[level+1])
	if err != nil {
		return err
	}
	return p.write(n)
}

// TextStyles is the list styles that a paragraph inherits from, nearest first:
// for a slide, the shape's own a:lstStyle, the layout and master
// placeholders', the master's text style and the presentation's default.
type TextStyles []ListStyle

// Paragraph returns the properties in force for a paragraph whose own
// properties are direct. The level of direct selects the level of each style,
// and a style's level entry is stronger than its defaults. The DefaultRun of
// the result is what the runs of the paragraph inherit.
func (s TextStyles) Paragraph(direct ParagraphProperties) ParagraphProperties {
	level := min(max(direct.Level.Value, 0), 8)
	out := direct
	for i := range s {
		out = out.Inherit(s[i].Levels[level]).Inherit(s[i].Default)
	}
	out.Level = Some(level)
	return out
}

// Paragraph makes the colours of a paragraph's properties absolute and
// replaces theme font references with typefaces.
func (r *Resolver) Paragraph(p ParagraphProperties) ParagraphProperties {
	p.DefaultRun = r.Run(p.DefaultRun)
	if p.BulletColor.Set && !p.BulletColor.Value.FollowText {
		p.BulletColor.Value.Color = p.BulletColor.Value.Color.Absolute(r.Colors(Color{}))
	}
	if p.BulletFont.Set && !p.BulletFont.Value.FollowText {
		p.BulletFont.Value.Font.Typeface = r.typeface(p.BulletFont.Value.Font.Typeface)
	}
	return p
}

func (r *Resolver) typeface(name string) string {
	if r.Theme == nil {
		return name
	}
	return r.Theme.Fonts.Typeface(name, r.Script)
}

// Run does for run properties what [Resolver.Paragraph] does for a paragraph.
func (r *Resolver) Run(p RunProperties) RunProperties {
	ctx := r.Colors(Color{})
	p.Fill = p.Fill.Resolve(ctx)
	p.Outline = p.Outline.Resolve(ctx)
	p.Effects = p.Effects.Resolve(ctx)
	p.Highlight = p.Highlight.Absolute(ctx)
	p.UnderlineColor = p.UnderlineColor.Absolute(ctx)
	for _, f := range []*Opt[TextFont]{&p.Latin, &p.EastAsian, &p.ComplexScript, &p.Symbol} {
		if f.Set {
			f.Value.Typeface = r.typeface(f.Value.Typeface)
		}
	}
	return p
}
