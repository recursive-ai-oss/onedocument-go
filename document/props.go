package document

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// Font names the typeface of one of the four ranges of characters a run can
// use: a name, or a theme font, which wins when both are given.
type Font struct {
	Name Opt[string]
	// Theme is a theme font such as "minorHAnsi" or "majorEastAsia".
	Theme Opt[string]
}

func (f *Font) over(src Font) {
	// A name and a theme font written at one level replace whatever was
	// inherited of either.
	if src.Name.Set || src.Theme.Set {
		*f = src
	}
}

// RunProperties is the direct formatting of a run, a paragraph mark or a style.
// Only the properties that are set are stated; see [Opt].
type RunProperties struct {
	Style Opt[string] // character style id

	ASCII, HighANSI, EastAsia, ComplexScript Font
	// FontHint tells which font an ambiguous character uses: "default",
	// "eastAsia" or "cs".
	FontHint Opt[string]

	Bold, BoldComplex, Italic, ItalicComplex                     Opt[bool]
	Caps, SmallCaps, Strike, DoubleStrike                        Opt[bool]
	Outline, Shadow, Emboss, Imprint                             Opt[bool]
	Hidden, WebHidden, SpecHidden, NoProof, RightToLeft, Complex Opt[bool]

	Size, SizeComplex Opt[HalfPoints]
	Color             Opt[ColorRef]
	Underline         Opt[Underline]
	// Highlight is a highlighter colour name such as "yellow", or "none".
	Highlight     Opt[string]
	Shading       Opt[Shading]
	Border        Opt[Border]
	VerticalAlign Opt[VertAlign]
	// Position raises (or, negative, lowers) the text.
	Position Opt[HalfPoints]
	// Spacing is added between characters.
	Spacing Opt[Twips]
	// Scale is the horizontal scale in percent.
	Scale Opt[int]
	// Kern is the smallest size that is kerned; zero turns kerning off.
	Kern     Opt[HalfPoints]
	Emphasis Opt[string]
	// Language, LanguageEastAsia and LanguageBidi are language tags.
	Language, LanguageEastAsia, LanguageBidi Opt[string]
}

// toggles are the properties that combine by exclusive or through the style
// hierarchy (ECMA-376 Part 1, 17.7.3).
func (r *RunProperties) toggles() [12]*Opt[bool] {
	return [12]*Opt[bool]{&r.Bold, &r.BoldComplex, &r.Italic, &r.ItalicComplex, &r.Caps, &r.SmallCaps,
		&r.Strike, &r.Outline, &r.Shadow, &r.Emboss, &r.Imprint, &r.Hidden}
}

var toggleNames = [12]string{"b", "bCs", "i", "iCs", "caps", "smallCaps", "strike", "outline", "shadow", "emboss", "imprint", "vanish"}

// flags are the other on/off properties.
func (r *RunProperties) flags() [6]*Opt[bool] {
	return [6]*Opt[bool]{&r.DoubleStrike, &r.WebHidden, &r.SpecHidden, &r.NoProof, &r.RightToLeft, &r.Complex}
}

var flagNames = [6]string{"dstrike", "webHidden", "specVanish", "noProof", "rtl", "cs"}

// overlay lays src on r: what src sets wins. Toggle properties are overlaid
// like any other, as within one level of the hierarchy.
func (r *RunProperties) overlay(src *RunProperties) {
	over(&r.Style, src.Style)
	r.ASCII.over(src.ASCII)
	r.HighANSI.over(src.HighANSI)
	r.EastAsia.over(src.EastAsia)
	r.ComplexScript.over(src.ComplexScript)
	over(&r.FontHint, src.FontHint)
	dt, st := r.toggles(), src.toggles()
	for i := range dt {
		over(dt[i], *st[i])
	}
	df, sf := r.flags(), src.flags()
	for i := range df {
		over(df[i], *sf[i])
	}
	over(&r.Size, src.Size)
	over(&r.SizeComplex, src.SizeComplex)
	over(&r.Color, src.Color)
	over(&r.Underline, src.Underline)
	over(&r.Highlight, src.Highlight)
	over(&r.Shading, src.Shading)
	over(&r.Border, src.Border)
	over(&r.VerticalAlign, src.VerticalAlign)
	over(&r.Position, src.Position)
	over(&r.Spacing, src.Spacing)
	over(&r.Scale, src.Scale)
	over(&r.Kern, src.Kern)
	over(&r.Emphasis, src.Emphasis)
	over(&r.Language, src.Language)
	over(&r.LanguageEastAsia, src.LanguageEastAsia)
	over(&r.LanguageBidi, src.LanguageBidi)
}

func optString(n markup.Node, local string) Opt[string] {
	if v, ok := attr(n, local); ok {
		return Set(v)
	}
	return Opt[string]{}
}

func optInt[T ~int | ~int32](n markup.Node, local string, perPoint float64) Opt[T] {
	if s, ok := attr(n, local); ok {
		if v, ok := measure(strings.TrimSuffix(s, "%"), perPoint); ok {
			return Set(T(v))
		}
	}
	return Opt[T]{}
}

func parseColor(n markup.Node, value, theme, tint, shade string) ColorRef {
	return ColorRef{Value: Color(attrS(n, value)), Theme: attrS(n, theme), Tint: attrS(n, tint), Shade: attrS(n, shade)}
}

func parseBorder(n markup.Node) Border {
	b := Border{Style: val(n), Color: parseColor(n, "color", "themeColor", "themeTint", "themeShade")}
	if v, ok := intAttr(n, "sz"); ok {
		b.Width = EighthPoints(v)
	}
	b.Space, _ = intAttr(n, "space")
	v, ok := attr(n, "shadow")
	b.Shadow = ok && onOff(v)
	v, ok = attr(n, "frame")
	b.Frame = ok && onOff(v)
	return b
}

func parseShading(n markup.Node) Shading {
	return Shading{Pattern: val(n),
		Fill:  parseColor(n, "fill", "themeFill", "themeFillTint", "themeFillShade"),
		Color: parseColor(n, "color", "themeColor", "themeTint", "themeShade")}
}

func parseRunProperties(rPr markup.Node) RunProperties {
	var r RunProperties
	if rPr.IsZero() {
		return r
	}
	for c := range kids(rPr) {
		name := wName(c)
		if i := slices.Index(toggleNames[:], name); i >= 0 {
			*r.toggles()[i] = Set(toggle(c))
			continue
		}
		if i := slices.Index(flagNames[:], name); i >= 0 {
			*r.flags()[i] = Set(toggle(c))
			continue
		}
		v := optString(c, "val")
		switch name {
		case "rStyle":
			r.Style = v
		case "rFonts":
			for _, f := range []struct {
				font        *Font
				name, theme string
			}{{&r.ASCII, "ascii", "asciiTheme"}, {&r.HighANSI, "hAnsi", "hAnsiTheme"}, {&r.EastAsia, "eastAsia", "eastAsiaTheme"}, {&r.ComplexScript, "cs", "cstheme"}} {
				f.font.Name, f.font.Theme = optString(c, f.name), optString(c, f.theme)
			}
			r.FontHint = optString(c, "hint")
		case "sz":
			r.Size = optInt[HalfPoints](c, "val", 2)
		case "szCs":
			r.SizeComplex = optInt[HalfPoints](c, "val", 2)
		case "color":
			r.Color = Set(parseColor(c, "val", "themeColor", "themeTint", "themeShade"))
		case "u":
			u := Underline{Style: v.Or("none"), Color: parseColor(c, "color", "themeColor", "themeTint", "themeShade")}
			r.Underline = Set(u)
		case "highlight":
			r.Highlight = v
		case "shd":
			r.Shading = Set(parseShading(c))
		case "bdr":
			r.Border = Set(parseBorder(c))
		case "vertAlign":
			if i := slices.Index(vertAlignNames[:], v.Value); i >= 0 {
				r.VerticalAlign = Set(VertAlign(i))
			}
		case "position":
			r.Position = optInt[HalfPoints](c, "val", 2)
		case "spacing":
			r.Spacing = optInt[Twips](c, "val", 20)
		case "w":
			r.Scale = optInt[int](c, "val", 1)
		case "kern":
			r.Kern = optInt[HalfPoints](c, "val", 2)
		case "em":
			r.Emphasis = v
		case "lang":
			r.Language, r.LanguageEastAsia, r.LanguageBidi = v, optString(c, "eastAsia"), optString(c, "bidi")
		}
	}
	return r
}

// attrs appends name, value pairs for the values that are not empty.
func attrs(pairs ...string) []string {
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			out = append(out, pairs[i], pairs[i+1])
		}
	}
	return out
}

func colorAttrs(c ColorRef, value, theme, tint, shade string) []string {
	v := c.Value
	if v == "" && c.Theme != "" {
		v = "auto"
	}
	return attrs(value, string(v), theme, c.Theme, tint, c.Tint, shade, c.Shade)
}

func (t tag) border(name string, b Border) string {
	a := attrs("val", b.Style)
	if b.Style == "" {
		a = []string{"val", "nil"}
	}
	a = append(a, "sz", itoa(int(b.Width)), "space", itoa(b.Space))
	a = append(a, colorAttrs(b.Color, "color", "themeColor", "themeTint", "themeShade")...)
	if b.Shadow {
		a = append(a, "shadow", "1")
	}
	if b.Frame {
		a = append(a, "frame", "1")
	}
	return t.el(name, "", a...)
}

func (t tag) shading(s Shading) string {
	pattern := s.Pattern
	if pattern == "" {
		pattern = "clear"
	}
	a := []string{"val", pattern}
	a = append(a, colorAttrs(s.Color, "color", "themeColor", "themeTint", "themeShade")...)
	a = append(a, colorAttrs(s.Fill, "fill", "themeFill", "themeFillTint", "themeFillShade")...)
	return t.el("shd", "", a...)
}

func (t tag) onOff(name string, on bool) string {
	if on {
		return t.el(name, "")
	}
	return t.el(name, "", "val", "0")
}

// setAttrs sets the given attributes of the child element local of parent,
// creating it, and removes those listed in drop.
func setAttrs(parent markup.Node, o map[string]int, local string, set []string, drop ...string) error {
	if len(set) == 0 {
		return nil
	}
	c, err := ensure(parent, o, local)
	if err != nil {
		return err
	}
	for _, d := range drop {
		c.RemoveAttr(nsW, d)
	}
	for i := 0; i+1 < len(set); i += 2 {
		if err := setW(c, set[i], set[i+1]); err != nil {
			return err
		}
	}
	return nil
}

func writeRunProperties(rPr markup.Node, p RunProperties) error {
	t := writer(rPr)
	var err error
	set := func(local, fragment string) {
		if err == nil {
			err = replaceChild(rPr, rPrOrder, local, fragment)
		}
	}
	str := func(local string, v Opt[string]) {
		if v.Set {
			if v.Value == "" {
				set(local, "")
				return
			}
			set(local, t.el(local, "", "val", v.Value))
		}
	}
	num := func(local string, v int, ok bool) {
		if ok {
			set(local, t.el(local, "", "val", itoa(v)))
		}
	}
	str("rStyle", p.Style)

	var fonts, drop []string
	for _, f := range []struct {
		font        Font
		name, theme string
	}{{p.ASCII, "ascii", "asciiTheme"}, {p.HighANSI, "hAnsi", "hAnsiTheme"}, {p.EastAsia, "eastAsia", "eastAsiaTheme"}, {p.ComplexScript, "cs", "cstheme"}} {
		if v, ok := f.font.Theme.Get(); ok {
			fonts, drop = append(fonts, f.theme, v), append(drop, f.name)
		} else if v, ok := f.font.Name.Get(); ok {
			fonts, drop = append(fonts, f.name, v), append(drop, f.theme)
		}
	}
	if v, ok := p.FontHint.Get(); ok {
		fonts = append(fonts, "hint", v)
	}
	if err = setAttrs(rPr, rPrOrder, "rFonts", fonts, drop...); err != nil {
		return err
	}
	for i, v := range p.toggles() {
		if v.Set {
			set(toggleNames[i], t.onOff(toggleNames[i], v.Value))
		}
	}
	for i, v := range p.flags() {
		if v.Set {
			set(flagNames[i], t.onOff(flagNames[i], v.Value))
		}
	}
	num("sz", int(p.Size.Value), p.Size.Set)
	num("szCs", int(p.SizeComplex.Value), p.SizeComplex.Set)
	if v, ok := p.Color.Get(); ok {
		set("color", t.el("color", "", colorAttrs(v, "val", "themeColor", "themeTint", "themeShade")...))
	}
	if v, ok := p.Underline.Get(); ok {
		a := []string{"val", v.Style}
		if v.Style == "" {
			a[1] = "none"
		}
		set("u", t.el("u", "", append(a, colorAttrs(v.Color, "color", "themeColor", "themeTint", "themeShade")...)...))
	}
	str("highlight", p.Highlight)
	if v, ok := p.Shading.Get(); ok {
		set("shd", t.shading(v))
	}
	if v, ok := p.Border.Get(); ok {
		set("bdr", t.border("bdr", v))
	}
	if v, ok := p.VerticalAlign.Get(); ok && int(v) < len(vertAlignNames) {
		set("vertAlign", t.el("vertAlign", "", "val", vertAlignNames[v]))
	}
	num("position", int(p.Position.Value), p.Position.Set)
	num("spacing", int(p.Spacing.Value), p.Spacing.Set)
	num("w", p.Scale.Value, p.Scale.Set)
	num("kern", int(p.Kern.Value), p.Kern.Set)
	str("em", p.Emphasis)
	var lang []string
	for _, l := range []struct {
		name string
		v    Opt[string]
	}{{"val", p.Language}, {"eastAsia", p.LanguageEastAsia}, {"bidi", p.LanguageBidi}} {
		if l.v.Set {
			lang = append(lang, l.name, l.v.Value)
		}
	}
	if err == nil {
		err = setAttrs(rPr, rPrOrder, "lang", lang)
	}
	return err
}

// ParagraphBorders are the borders of a paragraph.
type ParagraphBorders struct {
	Top, Left, Bottom, Right Opt[Border]
	// Between separates paragraphs that share borders; Bar is drawn in the
	// margin.
	Between, Bar Opt[Border]
}

func (b *ParagraphBorders) sides() [6]*Opt[Border] {
	return [6]*Opt[Border]{&b.Top, &b.Left, &b.Bottom, &b.Right, &b.Between, &b.Bar}
}

var paraBorderNames = [6]string{"top", "left", "bottom", "right", "between", "bar"}

// ParagraphProperties is the direct formatting of a paragraph or a style. Only
// the properties that are set are stated; see [Opt].
type ParagraphProperties struct {
	Style     Opt[string] // paragraph style id
	Alignment Opt[Alignment]

	// IndentStart and IndentEnd are the indents from the leading and the
	// trailing margin. FirstLine indents the first line further and Hanging
	// less; setting one clears the other.
	IndentStart, IndentEnd, FirstLine, Hanging Opt[Twips]

	SpaceBefore, SpaceAfter Opt[Twips]
	// AutoBefore and AutoAfter replace the space by the application's own, as
	// in web pages.
	AutoBefore, AutoAfter Opt[bool]
	LineSpacing           Opt[LineSpacing]

	KeepNext, KeepLines, PageBreakBefore, WidowControl     Opt[bool]
	ContextualSpacing, SuppressLineNumbers, SuppressHyphen Opt[bool]
	RightToLeft, MirrorIndents, SnapToGrid, WordWrap       Opt[bool]

	// OutlineLevel is 0 to 8; 9 is body text.
	OutlineLevel Opt[int]
	// NumID and Level place the paragraph in a list; a NumID of 0 takes it
	// out of one.
	NumID, Level Opt[int]
	// Tabs are the tab stops stated here.
	Tabs    []TabStop
	Borders ParagraphBorders
	Shading Opt[Shading]
}

func (p *ParagraphProperties) flags() [11]*Opt[bool] {
	return [11]*Opt[bool]{&p.KeepNext, &p.KeepLines, &p.PageBreakBefore, &p.WidowControl, &p.ContextualSpacing,
		&p.SuppressLineNumbers, &p.SuppressHyphen, &p.RightToLeft, &p.MirrorIndents, &p.SnapToGrid, &p.WordWrap}
}

var paraFlagNames = [11]string{"keepNext", "keepLines", "pageBreakBefore", "widowControl", "contextualSpacing",
	"suppressLineNumbers", "suppressAutoHyphens", "bidi", "mirrorIndents", "snapToGrid", "wordWrap"}

// overlay lays src on p: what src sets wins.
func (p *ParagraphProperties) overlay(src *ParagraphProperties) {
	over(&p.Style, src.Style)
	over(&p.Alignment, src.Alignment)
	over(&p.IndentStart, src.IndentStart)
	over(&p.IndentEnd, src.IndentEnd)
	if src.FirstLine.Set || src.Hanging.Set {
		p.FirstLine, p.Hanging = src.FirstLine, src.Hanging
	}
	over(&p.SpaceBefore, src.SpaceBefore)
	over(&p.SpaceAfter, src.SpaceAfter)
	over(&p.AutoBefore, src.AutoBefore)
	over(&p.AutoAfter, src.AutoAfter)
	over(&p.LineSpacing, src.LineSpacing)
	df, sf := p.flags(), src.flags()
	for i := range df {
		over(df[i], *sf[i])
	}
	over(&p.OutlineLevel, src.OutlineLevel)
	over(&p.NumID, src.NumID)
	over(&p.Level, src.Level)
	if len(src.Tabs) > 0 {
		p.Tabs = mergeTabs(p.Tabs, src.Tabs)
	}
	db, sb := p.Borders.sides(), src.Borders.sides()
	for i := range db {
		over(db[i], *sb[i])
	}
	over(&p.Shading, src.Shading)
}

// mergeTabs applies the stops of src to those of dst: a stop replaces the one at
// its position and "clear" removes it. The result is sorted and new.
func mergeTabs(dst, src []TabStop) []TabStop {
	at := make(map[Twips]TabStop, len(dst)+len(src))
	for _, t := range dst {
		at[t.Position] = t
	}
	for _, t := range src {
		if t.Alignment == "clear" {
			delete(at, t.Position)
			continue
		}
		at[t.Position] = t
	}
	out := make([]TabStop, 0, len(at))
	for _, t := range at {
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, b TabStop) int { return int(a.Position) - int(b.Position) })
	return out
}

func parseParagraphProperties(pPr markup.Node) ParagraphProperties {
	var p ParagraphProperties
	if pPr.IsZero() {
		return p
	}
	for c := range kids(pPr) {
		name := wName(c)
		if i := slices.Index(paraFlagNames[:], name); i >= 0 {
			*p.flags()[i] = Set(toggle(c))
			continue
		}
		switch name {
		case "pStyle":
			p.Style = optString(c, "val")
		case "jc":
			if a, ok := parseAlignment(val(c)); ok {
				p.Alignment = Set(a)
			}
		case "ind":
			first := func(a, b string) Opt[Twips] {
				if v := twipsAttr(c, a); v.Set {
					return v
				}
				return twipsAttr(c, b)
			}
			p.IndentStart, p.IndentEnd = first("start", "left"), first("end", "right")
			p.FirstLine, p.Hanging = twipsAttr(c, "firstLine"), twipsAttr(c, "hanging")
			if p.Hanging.Set {
				p.FirstLine = Opt[Twips]{}
			}
		case "spacing":
			p.SpaceBefore, p.SpaceAfter = twipsAttr(c, "before"), twipsAttr(c, "after")
			if v, ok := attr(c, "beforeAutospacing"); ok {
				p.AutoBefore = Set(onOff(v))
			}
			if v, ok := attr(c, "afterAutospacing"); ok {
				p.AutoAfter = Set(onOff(v))
			}
			if v, ok := twipsAttr(c, "line").Get(); ok {
				l := LineSpacing{Value: int32(v)}
				switch attrS(c, "lineRule") {
				case "atLeast":
					l.Rule = LineAtLeast
				case "exact":
					l.Rule = LineExactly
				}
				p.LineSpacing = Set(l)
			}
		case "outlineLvl":
			if v, ok := intAttr(c, "val"); ok && v >= 0 && v <= 9 {
				p.OutlineLevel = Set(v)
			}
		case "numPr":
			if v, ok := childInt(c, "numId"); ok {
				p.NumID = Set(v)
			}
			if v, ok := childInt(c, "ilvl"); ok && v >= 0 && v <= 8 {
				p.Level = Set(v)
			}
		case "tabs":
			for tab := range kids(c) {
				pos, ok := twipsAttr(tab, "pos").Get()
				if !isW(tab, "tab") || !ok {
					continue
				}
				a := val(tab)
				switch a {
				case "left":
					a = "start"
				case "right":
					a = "end"
				}
				leader := attrS(tab, "leader")
				if leader == "none" {
					leader = ""
				}
				p.Tabs = append(p.Tabs, TabStop{pos, a, leader})
			}
		case "pBdr":
			for side := range kids(c) {
				n := wName(side)
				switch n {
				case "start":
					n = "left"
				case "end":
					n = "right"
				}
				if i := slices.Index(paraBorderNames[:], n); i >= 0 {
					*p.Borders.sides()[i] = Set(parseBorder(side))
				}
			}
		case "shd":
			p.Shading = Set(parseShading(c))
		}
	}
	return p
}

func writeParagraphProperties(pPr markup.Node, p ParagraphProperties) error {
	t := writer(pPr)
	var err error
	set := func(local, fragment string) {
		if err == nil {
			err = replaceChild(pPr, pPrOrder, local, fragment)
		}
	}
	if v, ok := p.Style.Get(); ok {
		if v == "" {
			set("pStyle", "")
		} else {
			set("pStyle", t.el("pStyle", "", "val", v))
		}
	}
	for i, v := range p.flags() {
		if v.Set {
			set(paraFlagNames[i], t.onOff(paraFlagNames[i], v.Value))
		}
	}
	if p.NumID.Set || p.Level.Set {
		old := parseParagraphProperties(pPr)
		inner := ""
		level, id := old.Level, old.NumID
		over(&level, p.Level)
		over(&id, p.NumID)
		if v, ok := level.Get(); ok {
			inner += t.el("ilvl", "", "val", itoa(v))
		}
		if v, ok := id.Get(); ok {
			inner += t.el("numId", "", "val", itoa(v))
		}
		set("numPr", t.el("numPr", inner))
	}
	if err != nil {
		return err
	}
	if v, ok := p.Alignment.Get(); ok {
		set("jc", t.el("jc", "", "val", v.String()))
	}

	var ind, drop []string
	twips := func(list *[]string, name string, v Opt[Twips]) {
		if v.Set {
			*list = append(*list, name, itoa(int(v.Value)))
		}
	}
	// An attribute already there under the newer name is replaced too.
	if p.IndentStart.Set {
		drop = append(drop, "start", "startChars", "leftChars")
	}
	if p.IndentEnd.Set {
		drop = append(drop, "end", "endChars", "rightChars")
	}
	if p.FirstLine.Set {
		drop = append(drop, "hanging", "hangingChars", "firstLineChars")
	}
	if p.Hanging.Set {
		drop = append(drop, "firstLine", "firstLineChars", "hangingChars")
	}
	twips(&ind, "left", p.IndentStart)
	twips(&ind, "right", p.IndentEnd)
	twips(&ind, "firstLine", p.FirstLine)
	twips(&ind, "hanging", p.Hanging)
	if err = setAttrs(pPr, pPrOrder, "ind", ind, drop...); err != nil {
		return err
	}
	var spacing []string
	twips(&spacing, "before", p.SpaceBefore)
	twips(&spacing, "after", p.SpaceAfter)
	if v, ok := p.AutoBefore.Get(); ok {
		spacing = append(spacing, "beforeAutospacing", boolText(v))
	}
	if v, ok := p.AutoAfter.Get(); ok {
		spacing = append(spacing, "afterAutospacing", boolText(v))
	}
	if v, ok := p.LineSpacing.Get(); ok && int(v.Rule) < len(lineRuleNames) {
		spacing = append(spacing, "line", itoa(int(v.Value)), "lineRule", lineRuleNames[v.Rule])
	}
	if err = setAttrs(pPr, pPrOrder, "spacing", spacing); err != nil {
		return err
	}
	if v, ok := p.OutlineLevel.Get(); ok {
		set("outlineLvl", t.el("outlineLvl", "", "val", itoa(v)))
	}
	if len(p.Tabs) > 0 {
		list := slices.Clone(parseParagraphProperties(pPr).Tabs)
		for _, s := range p.Tabs {
			list = slices.DeleteFunc(list, func(x TabStop) bool { return x.Position == s.Position })
			list = append(list, s)
		}
		slices.SortStableFunc(list, func(a, b TabStop) int { return int(a.Position) - int(b.Position) })
		var b strings.Builder
		for _, s := range list {
			a := s.Alignment
			switch a {
			case "start", "":
				a = "left"
			case "end":
				a = "right"
			}
			b.WriteString(t.el("tab", "", attrs("val", a, "leader", s.Leader, "pos", itoa(int(s.Position)))...))
		}
		set("tabs", t.el("tabs", b.String()))
	}
	sides := p.Borders.sides()
	if slices.ContainsFunc(sides[:], func(o *Opt[Border]) bool { return o.Set }) {
		old := parseParagraphProperties(pPr).Borders
		dst := old.sides()
		var b strings.Builder
		for i := range dst {
			over(dst[i], *sides[i])
			if dst[i].Set {
				b.WriteString(t.border(paraBorderNames[i], dst[i].Value))
			}
		}
		// The schema puts left before bottom.
		set("pBdr", t.el("pBdr", b.String()))
	}
	if v, ok := p.Shading.Get(); ok {
		set("shd", t.shading(v))
	}
	return err
}

func boolText(v bool) string {
	if v {
		return "1"
	}
	return "0"
}
