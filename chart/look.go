package chart

import (
	"image/color"
	"math"

	"recursiveai.org/go/onedocument/drawing"
)

// This file decides what a part of a chart looks like when the chart itself
// says nothing. In order of precedence: the chart style and colour parts of the
// file ([MS-ODRAWXML] 2.8), else the built-in style that c:style names
// (ECMA-376 Part 1, 21.2.3.46), else a plain default.

// element is a kind of part of a chart that has default formatting.
type element uint8

const (
	elChartArea element = iota
	elPlotArea
	elCategoryAxis
	elValueAxis
	elSeriesAxis
	elMajorGrid
	elMinorGrid
	elTitle
	elAxisTitle
	elLegend
	elDataLabel
	elDataTable
	elDataPoint
	elDataPointLine
	elDataPointMarker
	elUpBar
	elDownBar
	elDropLine
	elHighLowLine
	elErrorBar
	elSeriesLine
	elTrendline
	elTrendlineLabel
	elements
)

// paints is the default fill and line of a part; a nil one is not drawn.
type paints struct {
	fill *Paint
	line *Stroke
}

// el returns the default formatting of a part that does not belong to a series.
func (l *layouter) el(e element) paints {
	if v, ok := l.partStyle(e, 0, 1); ok {
		return v
	}
	if l.c.Style > 0 {
		return l.builtIn(e, 0, 1)
	}
	return l.plain(e, 0)
}

// point returns the default formatting of the data of a series or point: the
// index-th of count, for elDataPoint, elDataPointLine and elDataPointMarker.
func (l *layouter) point(e element, index, count int) paints {
	index = max(index, 0)
	count = max(count, index+1)
	if v, ok := l.partStyle(e, index, count); ok {
		return v
	}
	if l.c.Style > 0 {
		return l.builtIn(e, index, count)
	}
	v := l.plain(e, index)
	if e == elDataPoint && l.c.parts.hasColors() {
		v.fill = &Paint{Color: l.color(index, count)}
	}
	return v
}

// plain is the default of a chart that names no style.
func (l *layouter) plain(e element, i int) paints {
	line := func(name string, mod, off int32, width float64) *Stroke {
		return &Stroke{Color: l.c.scheme(name, mod, off), Width: width}
	}
	fill := func(name string, mod, off int32) *Paint { return &Paint{Color: l.c.scheme(name, mod, off)} }
	switch e {
	case elChartArea:
		return paints{fill("bg1", 0, 0), line("tx1", 15000, 85000, 0.75)}
	case elCategoryAxis, elValueAxis, elSeriesAxis:
		return paints{line: line("tx1", 25000, 75000, 0.75)}
	case elMajorGrid, elDataTable:
		return paints{line: line("tx1", 15000, 85000, 0.75)}
	case elMinorGrid:
		return paints{line: line("tx1", 5000, 95000, 0.75)}
	case elDataPoint:
		return paints{fill: &Paint{Color: l.color(i, i+1)}}
	case elDataPointLine:
		return paints{line: &Stroke{Color: l.color(i, i+1), Width: 2.25}}
	case elDataPointMarker:
		v := l.color(i, i+1)
		return paints{&Paint{Color: v}, &Stroke{Color: v, Width: 0.75}}
	case elUpBar:
		return paints{fill("bg1", 0, 0), line("tx1", 65000, 35000, 0.75)}
	case elDownBar:
		return paints{fill("tx1", 75000, 25000), line("tx1", 65000, 35000, 0.75)}
	case elDropLine:
		return paints{line: line("tx1", 50000, 50000, 0.75)}
	case elHighLowLine:
		return paints{line: line("tx1", 75000, 25000, 0.75)}
	case elErrorBar:
		return paints{line: line("tx1", 65000, 35000, 0.75)}
	case elSeriesLine:
		return paints{line: line("tx1", 35000, 65000, 0.75)}
	case elTrendline:
		return paints{line: line("tx1", 0, 0, 0.75)}
	}
	return paints{}
}

// ---- the built-in styles ----

// shaded is a colour of the style tables: "n% tint of c" is a:tint, "n% shade
// of c" a:shade, both in percent.
func shaded(name string, op drawing.ColorOp, percent float64) drawing.Color {
	c := drawing.ThemeColorRef(name)
	if op != 0 {
		c = c.With(op, int32(math.Round(float64(max(0, min(100, percent))*1000))))
	}
	return c
}

func (l *layouter) rgb(c drawing.Color) color.NRGBA {
	v, ok := l.c.Color(c)
	if !ok {
		return color.NRGBA{0x80, 0x80, 0x80, 0xff}
	}
	return v
}

// themeWidth is the width in points of the theme's idx-th line style.
func (l *layouter) themeWidth(idx int) float64 {
	s := l.c.styles().Format.Line(idx)
	if s.Width.Set && s.Width.Value > 0 {
		return min(100, float64(s.Width.Value)/12700)
	}
	return 0.75
}

// themeFill is the idx-th fill of the theme in a colour; idx 1 is the subtle
// one and 3 the intense one.
func (l *layouter) themeFill(idx int, c drawing.Color) *Paint {
	f := l.c.styles().Format.Fill(idx)
	if f.Kind == drawing.FillUnset || f.Kind == drawing.NoFill || f.Kind == drawing.PictureFill {
		return &Paint{Color: l.rgb(c)}
	}
	return l.paintWith(f, &Paint{Color: l.rgb(c)}, c)
}

// fade spreads one colour from dark to light over count items (21.2.3.46,
// Table 5): the amount is -70 + 140 n / (highest + 1) percent with n counted
// from 1, so that a single item keeps the colour.
func fade(c drawing.Color, index, count int) drawing.Color {
	p := -70 + float64(140*float64(index+1))/float64(count+1)
	p = math.Round(float64(p*1000)) / 1000
	switch {
	case p < 0:
		return c.With(drawing.OpShade, int32(math.Round(float64((100+p)*1000))))
	case p > 0:
		return c.With(drawing.OpTint, int32(math.Round(float64((100-p)*1000))))
	}
	return c
}

// The patterns of the style tables (21.2.3.46, Table 6): tints of dk1 in
// percent.
var grayPatterns = map[int][6]float64{1: {88.5, 55, 78, 92.5, 70, 30}, 4: {5, 55, 78, 15, 70, 30}}

// pattern is the colour of the index-th of count items in a numbered pattern of
// Table 6. Each further round of six is darker or lighter as a set.
func pattern(n, index, count int) drawing.Color {
	var c drawing.Color
	switch n {
	case 2:
		c = drawing.ThemeColorRef(accents[index%6])
	case 3:
		c = shaded(accents[index%6], drawing.OpShade, 50)
	default:
		c = shaded("dk1", drawing.OpTint, grayPatterns[n][index%6])
	}
	if count <= 6 {
		return c
	}
	return fade(c, index/6, (count+5)/6)
}

// styleColor is the data colour of a built-in style (Table 5). The styles come
// in groups of eight: grays, the six accents, then one accent each.
func styleColor(style, index, count int) drawing.Color {
	switch g := (style - 1) % 8; {
	case style == 41:
		return pattern(4, index, count)
	case g == 0:
		return pattern(1, index, count)
	case g == 1:
		return pattern(2, index, count)
	default:
		return fade(drawing.ThemeColorRef(accents[g-2]), index, count)
	}
}

// dataColor is the colour of data under a built-in style, which the colour
// part of the file replaces.
func (l *layouter) dataColor(style, index, count int) drawing.Color {
	if c, ok := l.c.parts.color(index, count); ok {
		return c
	}
	return styleColor(style, index, count)
}

// builtIn is the default formatting of the built-in style of the chart,
// following the tables of ECMA-376 Part 1, 21.2.3.46. Effects are not drawn.
func (l *layouter) builtIn(e element, index, count int) paints {
	k := max(1, min(48, l.c.Style))
	accent := accents[(k-1)%8%6]
	if g := (k - 1) % 8; g >= 2 {
		accent = accents[g-2]
	}
	subtle := l.themeWidth(1)
	line := func(c drawing.Color) *Stroke { return &Stroke{Color: l.rgb(c), Width: subtle} }
	dk1, tx1 := drawing.ThemeColorRef("dk1"), drawing.ThemeColorRef("tx1")

	// Table 2: the lines of axes and gridlines, of the chart area and of the
	// other lines.
	axis, minor, area, other := tx1, shaded("tx1", drawing.OpTint, 50), shaded("tx1", drawing.OpTint, 75), tx1
	switch {
	case k >= 41:
		axis, minor, area, other = dk1, shaded("tx1", drawing.OpTint, 90), drawing.Color{}, drawing.ThemeColorRef("lt1")
	case k >= 35:
		axis, area, other = dk1, shaded("dk1", drawing.OpTint, 75), shaded("dk1", drawing.OpShade, 25)
	case k >= 33:
		axis, area, other = dk1, shaded("dk1", drawing.OpTint, 75), dk1
	}
	// The intense theme fill is that of styles 17-32 and 41-48.
	themed := 1
	if k >= 17 && k <= 32 || k >= 41 {
		themed = 3
	}

	switch e {
	case elChartArea:
		// Table 3.
		bg := drawing.ThemeColorRef("bg1")
		if k >= 41 {
			bg = dk1
		} else if k >= 33 {
			bg = drawing.ThemeColorRef("lt1")
		}
		out := paints{fill: l.themeFill(1, bg)}
		if area.IsSet() {
			out.line = line(area)
		}
		return out
	case elPlotArea:
		switch {
		case k >= 41:
			return paints{fill: l.themeFill(1, shaded("dk1", drawing.OpTint, 95))}
		case k >= 35:
			// The table says only "accent1-6"; a full accent would hide the
			// data drawn in it, so it is tinted like the plot of styles 33-34.
			return paints{fill: l.themeFill(1, shaded(accent, drawing.OpTint, 20))}
		case k >= 33:
			return paints{fill: l.themeFill(1, shaded("dk1", drawing.OpTint, 20))}
		}
		return paints{fill: l.themeFill(1, drawing.ThemeColorRef("bg1"))}
	case elCategoryAxis, elValueAxis, elSeriesAxis, elMajorGrid, elDataTable:
		return paints{line: line(axis)}
	case elMinorGrid:
		return paints{line: line(minor)}
	case elDropLine, elHighLowLine, elErrorBar, elSeriesLine, elTrendline:
		return paints{line: line(other)}
	case elUpBar, elDownBar:
		return l.upDownStyle(k, e == elUpBar, accent, themed)
	case elDataPoint:
		c := l.dataColor(k, index, count)
		out := paints{fill: l.themeFill(themed, c)}
		var border drawing.Color
		switch {
		case k >= 9 && k <= 16:
			border = drawing.ThemeColorRef("lt1")
		case k == 33:
			border = shaded("dk1", drawing.OpShade, 50)
		case k == 34:
			border = pattern(3, index, count)
		case k >= 35 && k <= 40:
			border = shaded(accent, drawing.OpShade, 50)
		}
		if border.IsSet() {
			out.line = line(border)
		}
		return out
	case elDataPointLine, elDataPointMarker:
		c := l.dataColor(k, index, count)
		if e == elDataPointMarker {
			return paints{l.themeFill(themed, c), line(c)}
		}
		// Table 5: the line width is the theme's times a factor.
		factor := 5.0
		switch {
		case k <= 8:
			factor = 3
		case k >= 25 && k <= 32:
			factor = 7
		}
		return paints{line: &Stroke{Color: l.rgb(c), Width: min(100, float64(subtle*factor))}}
	}
	return paints{}
}

// upDownStyle is Table 4 of 21.2.3.46.
func (l *layouter) upDownStyle(k int, up bool, accent string, themed int) paints {
	group := (k - 1) % 8
	var c, edge drawing.Color
	switch {
	case k >= 33 && k <= 40 && up:
		c = drawing.ThemeColorRef("lt1")
	case k == 42:
		c = drawing.ThemeColorRef("lt1")
		if !up {
			c = drawing.ThemeColorRef("dk1")
		}
	case k >= 35 && k <= 40:
		c = shaded(accent, drawing.OpShade, 25)
	case group == 0 || k == 41 || k == 33:
		c = shaded("dk1", drawing.OpTint, pick(up, 25, 85))
	case group == 1 || k == 34:
		c = shaded("dk1", drawing.OpTint, pick(up, 5, 95))
	case up:
		c = shaded(accent, drawing.OpTint, 25)
	default:
		c = shaded(accent, drawing.OpShade, 25)
	}
	switch {
	case k <= 16:
		edge = drawing.ThemeColorRef("tx1")
	case k == 33 || k == 34:
		edge = drawing.ThemeColorRef("dk1")
	case k >= 35 && k <= 40:
		edge = shaded(accent, drawing.OpShade, 25)
	}
	out := paints{fill: l.themeFill(themed, c)}
	if edge.IsSet() {
		out.line = &Stroke{Color: l.rgb(edge), Width: l.themeWidth(1)}
	}
	return out
}

func pick(first bool, a, b float64) float64 {
	if first {
		return a
	}
	return b
}

// color is the colour of the index-th of count series or points.
func (l *layouter) color(index, count int) color.NRGBA {
	index = max(index, 0)
	count = max(count, index+1)
	if c, ok := l.c.parts.color(index, count); ok {
		return l.rgb(c)
	}
	if l.c.Style > 0 {
		return l.rgb(styleColor(max(1, min(48, l.c.Style)), index, count))
	}
	return l.c.auto(index)
}

// seriesCount is one more than the highest series index of the chart.
func (c *Chart) seriesCount() int {
	n := 1
	for _, g := range c.Groups {
		for _, s := range g.Series {
			n = max(n, s.Index+1)
		}
	}
	return min(n, maxSeries)
}

// ---- text ----

// textOf is the style of the text of a part whose own formatting is own.
func (l *layouter) textOf(e element, own *TextFormat) textStyle {
	s := l.base
	if st, ok := l.partText(e, s); ok {
		return l.c.with(l.c.with(st, l.c.Text), own)
	}
	s = l.c.with(s, l.c.Text)
	builtIn := l.c.Style > 0
	switch e {
	case elTitle:
		// 21.2.3.46: the title is 120 % of the size of the chart's text.
		if builtIn {
			s.size = float64(s.size * 1.2)
		} else {
			s.size = float64(s.size * 1.4)
		}
	case elAxisTitle:
	default:
		return l.c.with(s, own)
	}
	if builtIn && (l.c.Text == nil || !l.c.Text.Bold.Set) {
		s.bold = true
	}
	return l.c.with(s, own)
}

// baseText is the text of a chart before any part says otherwise.
func (l *layouter) baseText() textStyle {
	s := textStyle{family: l.c.Typeface(""), size: 10, color: l.c.scheme("tx1", 65000, 35000)}
	if k := l.c.Style; k > 0 {
		// The text has the colour of the axis lines. Styles 41-48 give dk1 for
		// them on a dk1 background, so their text is lt1.
		name := "tx1"
		if k >= 41 {
			name = "lt1"
		} else if k >= 33 {
			name = "dk1"
		}
		s.color = l.c.scheme(name, 0, 0)
	}
	return s
}
