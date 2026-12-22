package rtfdoc

import (
	"bytes"
	"slices"

	"recursiveai.org/go/onedocument/internal/rtfread"
)

// charBase is the formatting a run has without stating anything: that of its
// styles.
type charBase struct {
	p rtfread.CharProps
	// styled has a character style, whose toggles combine with those of the
	// paragraph style, so that the run states all of them.
	styled bool
}

var highlights = map[string]string{"000000": "black", "0000FF": "blue", "00FFFF": "cyan", "00FF00": "green",
	"FF00FF": "magenta", "FF0000": "red", "FFFF00": "yellow", "FFFFFF": "white", "000080": "darkBlue",
	"008080": "darkCyan", "008000": "darkGreen", "800080": "darkMagenta", "800000": "darkRed", "808000": "darkYellow",
	"808080": "darkGray", "C0C0C0": "lightGray"}

func (x *builder) fonts(b *bytes.Buffer, name string) {
	el(b, "rFonts", "ascii", name, "hAnsi", name, "eastAsia", name, "cs", name)
}

func (x *builder) color(i int) string {
	if c := x.m.Color(i); c != "" {
		return c
	}
	return "auto"
}

// runProps writes what p states beyond base, in the order of CT_RPr.
func (x *builder) runProps(b *bytes.Buffer, p rtfread.CharProps, base charBase) {
	d := base.p
	if p.Style >= 0 {
		if id, ok := x.styleIDs[[2]int{1, p.Style}]; ok {
			val(b, "rStyle", id)
		}
	}
	if name := x.m.FontName(p.Font); name != "" && name != x.m.FontName(d.Font) {
		x.fonts(b, name)
	}
	toggle := func(on, was bool, names ...string) {
		if on != was || base.styled && (on || was) {
			for _, n := range names {
				onOff(b, n, on)
			}
		}
	}
	toggle(p.Bold, d.Bold, "b", "bCs")
	toggle(p.Italic, d.Italic, "i", "iCs")
	toggle(p.Caps, d.Caps, "caps")
	toggle(p.SmallCaps, d.SmallCaps, "smallCaps")
	toggle(p.Strike, d.Strike, "strike")
	toggle(p.DoubleStrike, d.DoubleStrike, "dstrike")
	toggle(p.Outline, d.Outline, "outline")
	toggle(p.Shadow, d.Shadow, "shadow")
	toggle(p.Emboss, d.Emboss, "emboss")
	toggle(p.Imprint, d.Imprint, "imprint")
	toggle(p.Hidden, d.Hidden, "vanish")
	if x.m.Color(p.Color) != x.m.Color(d.Color) {
		val(b, "color", x.color(p.Color))
	}
	if p.Spacing != d.Spacing {
		val(b, "spacing", num(p.Spacing))
	}
	if p.Scale != d.Scale {
		val(b, "w", num(p.Scale))
	}
	if p.Kern != d.Kern {
		val(b, "kern", num(p.Kern))
	}
	if p.Position != d.Position {
		val(b, "position", num(p.Position))
	}
	if p.Size != d.Size {
		val(b, "sz", num(p.Size))
		val(b, "szCs", num(p.Size))
	}
	// A highlight is one of sixteen colours; any other is a shading.
	highlight := func(c rtfread.CharProps) (string, string) {
		h, fill := x.m.Color(c.Highlight), x.m.Color(c.Back)
		if name, ok := highlights[h]; ok {
			return name, fill
		}
		if fill == "" {
			fill = h
		}
		return "", fill
	}
	mark, fill := highlight(p)
	wasMark, wasFill := highlight(d)
	if mark != wasMark {
		if mark == "" {
			mark = "none"
		}
		val(b, "highlight", mark)
	}
	if p.Underline != d.Underline {
		u := p.Underline
		if u == "" {
			u = "none"
		}
		if c := x.m.Color(p.UnderlineColor); c != "" {
			el(b, "u", "val", u, "color", c)
		} else {
			val(b, "u", u)
		}
	}
	if p.Border != d.Border && p.Border.Style != "" {
		x.border(b, "bdr", p.Border)
	}
	if fill != wasFill {
		x.shading(b, fill)
	}
	if p.Vertical != d.Vertical {
		val(b, "vertAlign", [3]string{"subscript", "baseline", "superscript"}[p.Vertical+1])
	}
	if p.RTL != d.RTL {
		onOff(b, "rtl", p.RTL)
	}
	if p.Lang != d.Lang {
		if tag := language(p.Lang); tag != "" {
			val(b, "lang", tag)
		}
	}
}

func (x *builder) shading(b *bytes.Buffer, fill string) {
	if fill == "" {
		fill = "auto"
	}
	el(b, "shd", "val", "clear", "color", "auto", "fill", fill)
}

func (x *builder) border(b *bytes.Buffer, side string, l rtfread.Border) {
	if l.Style == "" {
		return
	}
	width := l.Width
	if width == 0 {
		width = 10
	}
	// Twips to eighths of a point and to points.
	el(b, side, "val", l.Style, "sz", num(min(max(width*2/5, 2), 96)), "space", num(min(l.Space/20, 31)), "color", x.color(l.Color))
}

// paraProps writes what p states beyond base, in the order of CT_PPrBase.
// listed is the list the paragraph is in: its indents come between the
// style's and the paragraph's own, so these are stated.
func (x *builder) paraProps(b *bytes.Buffer, p, d rtfread.ParaProps, listed bool) {
	flag := func(on, was bool, name string) {
		if on != was {
			onOff(b, name, on)
		}
	}
	flag(p.KeepNext, d.KeepNext, "keepNext")
	flag(p.Keep, d.Keep, "keepLines")
	flag(p.PageBefore, d.PageBefore, "pageBreakBefore")
	if p.NoWidow != d.NoWidow || p.Widow != d.Widow {
		onOff(b, "widowControl", !p.NoWidow)
	}
	if listed {
		wrap(b, "numPr", func() {
			val(b, "ilvl", num(p.Level))
			val(b, "numId", num(p.List))
		})
	}
	if p.Borders != d.Borders {
		wrap(b, "pBdr", func() {
			x.border(b, "top", p.Borders.Top)
			x.border(b, "left", p.Borders.Left)
			x.border(b, "bottom", p.Borders.Bottom)
			x.border(b, "right", p.Borders.Right)
			x.border(b, "between", p.Borders.Between)
		})
	}
	if x.m.Color(p.Fill) != x.m.Color(d.Fill) {
		x.shading(b, x.m.Color(p.Fill))
	}
	if !slices.Equal(p.Tabs, d.Tabs) {
		wrap(b, "tabs", func() {
			for _, t := range d.Tabs {
				if !slices.ContainsFunc(p.Tabs, func(u rtfread.Tab) bool { return u.Pos == t.Pos }) {
					el(b, "tab", "val", "clear", "pos", num(t.Pos))
				}
			}
			for _, t := range p.Tabs {
				if slices.Contains(d.Tabs, t) {
					continue
				}
				if t.Leader == "" || t.Leader == "none" {
					el(b, "tab", "val", t.Align, "pos", num(t.Pos))
				} else {
					el(b, "tab", "val", t.Align, "leader", t.Leader, "pos", num(t.Pos))
				}
			}
		})
	}
	flag(p.RTL, d.RTL, "bidi")
	var spacing []string
	if p.Before != d.Before {
		spacing = append(spacing, "before", num(max(p.Before, 0)))
	}
	if p.BeforeAuto != d.BeforeAuto {
		spacing = append(spacing, "beforeAutospacing", bit(p.BeforeAuto))
	}
	if p.After != d.After {
		spacing = append(spacing, "after", num(max(p.After, 0)))
	}
	if p.AfterAuto != d.AfterAuto {
		spacing = append(spacing, "afterAutospacing", bit(p.AfterAuto))
	}
	if p.Line != d.Line || p.LineMultiple != d.LineMultiple {
		// \sl0 is single spacing; a negative value is an exact height.
		line, rule := p.Line, "atLeast"
		switch {
		case line == 0:
			line, rule = 240, "auto"
		case p.LineMultiple:
			line, rule = max(line, -line), "auto"
		case line < 0:
			line, rule = -line, "exact"
		}
		spacing = append(spacing, "line", num(line), "lineRule", rule)
	}
	if spacing != nil {
		el(b, "spacing", spacing...)
	}
	var ind []string
	if p.Left != d.Left || listed {
		ind = append(ind, "left", num(p.Left))
	}
	if p.Right != d.Right || listed {
		ind = append(ind, "right", num(p.Right))
	}
	if p.First != d.First || listed {
		if p.First < 0 {
			ind = append(ind, "hanging", num(-p.First))
		} else {
			ind = append(ind, "firstLine", num(p.First))
		}
	}
	if ind != nil {
		el(b, "ind", ind...)
	}
	flag(p.Contextual, d.Contextual, "contextualSpacing")
	if p.Align != d.Align {
		a := p.Align
		if a == "" {
			a = "left"
		}
		val(b, "jc", a)
	}
	if p.Outline != d.Outline {
		if p.Outline < 0 {
			val(b, "outlineLvl", "9")
		} else {
			val(b, "outlineLvl", num(p.Outline))
		}
	}
}

func bit(on bool) string {
	if on {
		return "1"
	}
	return "0"
}
