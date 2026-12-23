package chart

import (
	"image/color"
	"math"
	"slices"
	"strings"
	"sync"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/numfmt"
)

var defaultTheme = sync.OnceValue(func() *drawing.ThemeStyles {
	doc, err := markup.Parse(drawing.DefaultTheme())
	if err != nil {
		return &drawing.ThemeStyles{}
	}
	t, err := drawing.ParseTheme(doc)
	if err != nil {
		return &drawing.ThemeStyles{}
	}
	s := t.Styles()
	return &s
})

func (c *Chart) styles() *drawing.ThemeStyles {
	if c.Theme != nil {
		return c.Theme
	}
	return defaultTheme()
}

// Color returns what a colour comes to in this chart, through its theme and
// colour map. It reports false for an unset colour and for one that cannot be
// resolved.
func (c *Chart) Color(col drawing.Color) (color.NRGBA, bool) {
	if !col.IsSet() {
		return color.NRGBA{}, false
	}
	return col.Resolve(drawing.ColorContext{Scheme: &c.styles().Colors, Map: c.ColorMap})
}

// scheme resolves a theme colour, scaled in luminance when mod or off (in
// thousandths of a percent) say so.
func (c *Chart) scheme(name string, mod, off int32) color.NRGBA {
	col := drawing.ThemeColorRef(name)
	if mod != 0 {
		col = col.With(drawing.OpLumMod, mod)
	}
	if off != 0 {
		col = col.With(drawing.OpLumOff, off)
	}
	v, ok := c.Color(col)
	if !ok {
		return color.NRGBA{0x80, 0x80, 0x80, 0xff}
	}
	return v
}

// The variations Office's default colour style applies when it runs out of
// accents: lumMod and lumOff.
var variations = [][2]int32{{0, 0}, {60000, 0}, {80000, 20000}, {80000, 0}, {60000, 40000}, {50000, 0}, {70000, 30000}, {70000, 0}, {50000, 50000}}

var accents = [...]string{"accent1", "accent2", "accent3", "accent4", "accent5", "accent6"}

// auto is the automatic colour of the i-th series or point.
func (c *Chart) auto(i int) color.NRGBA {
	i = max(i, 0)
	v := variations[(i/6)%len(variations)]
	return c.scheme(accents[i%6], v[0], v[1])
}

// Typeface returns the typeface a font name stands for, following theme
// references such as "+mn-lt"; "" is the theme's body font.
func (c *Chart) Typeface(font string) string {
	if font == "" {
		font = "+mn-lt"
	}
	if f := c.styles().Fonts.Typeface(font, ""); f != "" {
		return f
	}
	return "Calibri"
}

// textStyle is the resolved style of a piece of text.
type textStyle struct {
	family       string
	size         float64
	bold, italic bool
	color        color.NRGBA
	rotation     drawing.Opt[float64] // degrees
}

// with applies the properties f sets.
func (c *Chart) with(s textStyle, f *TextFormat) textStyle {
	if f == nil {
		return s
	}
	if f.Size.Set {
		s.size = max(1, min(400, f.Size.Value))
	}
	if f.Bold.Set {
		s.bold = f.Bold.Value
	}
	if f.Italic.Set {
		s.italic = f.Italic.Value
	}
	if v, ok := c.Color(f.Color); ok {
		s.color = v
	}
	if f.Font != "" {
		s.family = c.Typeface(f.Font)
	}
	if f.Rotation.Set {
		s.rotation = drawing.Set(float64(f.Rotation.Value) / 60000)
	}
	return s
}

type layouter struct {
	c     *Chart
	fonts Fonts
	d     *Drawing
	base  textStyle
	// sizes caches the measurements of repeated strings.
	sizes map[measureKey][3]float64
	// nseries is one more than the highest series index.
	nseries int
	formats map[string]*numfmt.Format
}

type measureKey struct {
	text, family string
	size         float64
	bold, italic bool
}

func (l *layouter) measure(s string, st textStyle) (w, a, d float64) {
	k := measureKey{s, st.family, st.size, st.bold, st.italic}
	v, ok := l.sizes[k]
	if !ok {
		v[0], v[1], v[2] = l.fonts.MeasureText(s, st.family, st.size, st.bold, st.italic)
		l.sizes[k] = v
	}
	return v[0], v[1], v[2]
}

func (l *layouter) width(s string, st textStyle) float64 {
	w, _, _ := l.measure(s, st)
	return w
}

func (l *layouter) lineHeight(st textStyle) float64 {
	_, a, d := l.measure("Xg", st)
	return a + d
}

// substituted records that the family of a text is not the one drawn.
func (l *layouter) substituted(st textStyle) {
	fonts, ok := l.fonts.(interface {
		Substitute(family string, bold, italic bool) (layout.Substitution, bool)
	})
	if !ok {
		return
	}
	at, found := slices.BinarySearchFunc(l.d.Substitutions, st.family, func(o layout.Substitution, name string) int {
		return strings.Compare(o.Requested, name)
	})
	if found {
		return
	}
	if sub, ok := fonts.Substitute(st.family, st.bold, st.italic); ok {
		l.d.Substitutions = slices.Insert(l.d.Substitutions, at, sub)
	}
}

// text places a line of text so that the middle of its box is at (cx, cy),
// turned by rotation degrees about that middle. It returns the turned bounds.
func (l *layouter) text(s string, st textStyle, cx, cy, rotation float64) Rect {
	if s == "" {
		return Rect{X: cx, Y: cy}
	}
	l.substituted(st)
	w, a, d := l.measure(s, st)
	// The start of the baseline relative to the middle of the unturned box.
	dx, dy := -w/2, (a-d)/2
	sin, cos := math.Sin(rotation*math.Pi/180), math.Cos(rotation*math.Pi/180)
	t := &Text{Text: s, X: cx + float64(dx*cos) - float64(dy*sin), Y: cy + float64(dx*sin) + float64(dy*cos),
		Width: w, Ascent: a, Descent: d, Family: st.family, Size: st.size, Bold: st.bold, Italic: st.italic,
		Color: st.color, Rotation: rotation}
	l.d.Items = append(l.d.Items, Item{Text: t})
	return t.Bounds()
}

// turned is the size of the box of a w by h text turned by deg degrees.
func turned(w, h, deg float64) (float64, float64) {
	s, c := math.Abs(math.Sin(deg*math.Pi/180)), math.Abs(math.Cos(deg*math.Pi/180))
	return float64(w*c) + float64(h*s), float64(w*s) + float64(h*c)
}

// wrap breaks s at spaces into lines no wider than width where it can.
func (l *layouter) wrap(s string, st textStyle, width float64, maxLines int) []string {
	var out []string
	for para := range strings.SplitSeq(s, "\n") {
		if len(out) >= maxLines {
			break
		}
		if l.width(para, st) <= width {
			out = append(out, para)
			continue
		}
		line, used := "", 0.0
		space := l.width(" ", st)
		for word := range strings.FieldsSeq(para) {
			w := l.width(word, st)
			if line != "" && used+space+w > width && len(out) < maxLines-1 {
				out = append(out, line)
				line, used = word, w
				continue
			}
			if line != "" {
				line += " "
				used += space
			}
			line += word
			used += w
		}
		out = append(out, line)
	}
	return out
}

// lines places lines of text centred in a column around cx, from top down.
func (l *layouter) lines(lines []string, st textStyle, cx, top float64) {
	h := l.lineHeight(st)
	for i, s := range lines {
		l.text(s, st, cx, top+float64(h*(float64(i)+0.5)), 0)
	}
}

func (l *layouter) block(lines []string, st textStyle) (w, h float64) {
	for _, s := range lines {
		w = max(w, l.width(s, st))
	}
	return w, float64(float64(len(lines)) * l.lineHeight(st))
}

// ---- painting ----

// paint turns a fill into a paint; auto is used where the fill says nothing.
// A nil result paints nothing.
func (l *layouter) paint(f drawing.Fill, auto *Paint) *Paint {
	return l.paintWith(f, auto, drawing.Color{})
}

// paintWith is paint for a fill of a theme or style, in which phClr stands for
// ph.
func (l *layouter) paintWith(f drawing.Fill, auto *Paint, ph drawing.Color) *Paint {
	resolve := func(c drawing.Color) (color.NRGBA, bool) {
		if !c.IsSet() {
			return color.NRGBA{}, false
		}
		return c.Resolve(drawing.ColorContext{Scheme: &l.c.styles().Colors, Map: l.c.ColorMap, Placeholder: ph})
	}
	switch f.Kind {
	case drawing.NoFill:
		return nil
	case drawing.SolidFill:
		if v, ok := resolve(f.Color); ok {
			return &Paint{Color: v}
		}
	case drawing.GradientFill:
		if g := f.Gradient; g != nil && len(g.Stops) > 0 {
			out := &Gradient{Angle: float64(g.Angle) / 60000, Radial: g.Path != ""}
			for _, s := range g.Stops {
				v, _ := resolve(s.Color)
				out.Stops = append(out.Stops, Stop{float64(s.Position) / 100000, v})
			}
			slices.SortStableFunc(out.Stops, func(a, b Stop) int {
				if a.Position < b.Position {
					return -1
				}
				if a.Position > b.Position {
					return 1
				}
				return 0
			})
			return &Paint{Color: out.Stops[0].Color, Gradient: out}
		}
	case drawing.PatternFill:
		if f.Pattern != nil {
			// The defaults of a pattern that gives no colours are black on
			// white.
			fg, ok := resolve(f.Pattern.Foreground)
			if !ok {
				fg = color.NRGBA{A: 0xff}
			}
			bg, ok := resolve(f.Pattern.Background)
			if !ok {
				bg = color.NRGBA{0xff, 0xff, 0xff, 0xff}
			}
			return &Paint{Color: fg, Pattern: &Pattern{Preset: f.Pattern.Preset, Foreground: fg, Background: bg}}
		}
	}
	if auto == nil {
		return nil
	}
	p := *auto
	return &p
}

var dashes = map[string][]float64{
	"dot": {1, 3}, "dash": {4, 3}, "lgDash": {8, 3}, "dashDot": {4, 3, 1, 3}, "lgDashDot": {8, 3, 1, 3},
	"lgDashDotDot": {8, 3, 1, 3, 1, 3}, "sysDash": {3, 1}, "sysDot": {1, 1}, "sysDashDot": {3, 1, 1, 1}, "sysDashDotDot": {3, 1, 1, 1, 1, 1},
}

// stroke resolves the line of a format over a default one. A nil def draws
// nothing unless the format gives a line, which then has the given width.
func (l *layouter) stroke(f *Format, def *Stroke, width float64) *Stroke {
	s := Stroke{Width: width}
	if def != nil {
		s = *def
	}
	drawn := def != nil
	if f != nil && f.HasLine {
		line := f.Line
		if line.Width.Set {
			s.Width = max(0, min(100, float64(line.Width.Value)/12700))
		}
		if line.Fill.Kind != drawing.FillUnset {
			p := l.paint(line.Fill, nil)
			if p == nil {
				return nil
			}
			s.Color, drawn = p.Color, true
		}
		if line.Dash.Set {
			s.Dash = nil
		}
		for _, v := range dashes[line.Dash.Value] {
			s.Dash = append(s.Dash, float64(v*max(s.Width, 0.5)))
		}
	}
	if !drawn || s.Width <= 0 {
		return nil
	}
	return &s
}

func (l *layouter) draw(p Path, fill *Paint, stroke *Stroke) {
	if len(p) == 0 || fill == nil && stroke == nil {
		return
	}
	l.d.Items = append(l.d.Items, Item{Path: p, Fill: fill, Stroke: stroke})
}

// rect draws a rectangle unless it is too thin to be seen.
func (l *layouter) rect(x, y, w, h float64, fill *Paint, stroke *Stroke) {
	if w < 0.01 || h < 0.01 {
		return
	}
	l.draw(rectPath(x, y, w, h), fill, stroke)
}

func (l *layouter) segment(x0, y0, x1, y1 float64, s *Stroke) {
	var p Path
	p.move(x0, y0)
	p.line(x1, y1)
	l.draw(p, nil, s)
}

func (l *layouter) note(s string) {
	if !slices.Contains(l.d.Notes, s) {
		l.d.Notes = append(l.d.Notes, s)
	}
}

// ---- the chart ----

// LayoutOption changes how a chart is laid out.
type LayoutOption interface{ applyLayout(*layouter) }

type layoutOption func(*layouter)

func (o layoutOption) applyLayout(l *layouter) { o(l) }

// WithFonts sets what measures text. Without it every character is taken to
// be half an em wide.
func WithFonts(f Fonts) LayoutOption {
	return layoutOption(func(l *layouter) {
		if f != nil {
			l.fonts = f
		}
	})
}

// The gap between the parts of a chart and its edge, in points.
const pad = 7

// Layout lays the chart out in a box of the given size, at (0, 0). The
// drawing is in points. Sizes that are not positive give an empty drawing. The
// same chart, size and fonts give the same drawing.
func (c *Chart) Layout(w, h layout.Length, opts ...LayoutOption) *Drawing {
	width, height := w.Points(), h.Points()
	d := &Drawing{Width: width, Height: height}
	if !(width > 0 && height > 0 && width < 1e6 && height < 1e6) {
		d.Width, d.Height = 0, 0
		return d
	}
	l := &layouter{c: c, fonts: estimate{}, d: d, sizes: map[measureKey][3]float64{}, formats: map[string]*numfmt.Format{}}
	for _, o := range opts {
		o.applyLayout(l)
	}
	l.base = l.baseText()
	l.nseries = c.seriesCount()
	d.ChartArea = Rect{0, 0, width, height}
	d.Description = c.TitleText()
	for _, g := range c.Groups {
		if d.Description == "" && len(g.Series) > 0 {
			d.Description = g.Series[0].Name
		}
		if g.ThreeD {
			l.note("3-D charts are drawn flat.")
		}
	}
	d.PlotArea = d.ChartArea
	l.area()
	rest := Rect{pad, pad, max(0, width-2*pad), max(0, height-2*pad)}
	below := len(d.Items)
	rest = l.title(rest)
	rest = l.legend(rest)
	// The title and legend take their room first but are painted last, so that
	// they stay on top when they lie over the plot.
	top := slices.Clone(d.Items[below:])
	d.Items = d.Items[:below]
	l.plot(rest)
	d.Items = append(d.Items, top...)
	return d
}

func (l *layouter) area() {
	def := l.el(elChartArea)
	fill := drawing.Fill{}
	if f := l.c.AreaFormat; f != nil {
		fill = f.Fill
	}
	l.draw(rectPath(0, 0, l.d.Width, l.d.Height), l.paint(fill, def.fill), l.stroke(l.c.AreaFormat, def.line, 0.75))
}

// manual places a box of the automatic position and size where a manual layout
// says.
func (l *layouter) manual(m *ManualLayout, auto Rect) Rect {
	r := auto
	place := func(v drawing.Opt[float64], factor bool, was, whole float64) float64 {
		if !v.Set {
			return was
		}
		f := max(-2, min(2, v.Value))
		if factor {
			return was + float64(f*whole)
		}
		return float64(f * whole)
	}
	size := func(v drawing.Opt[float64], edge bool, at, was, whole float64) float64 {
		if !v.Set {
			return was
		}
		f := float64(max(0, min(2, v.Value)) * whole)
		if edge {
			return max(0, f-at)
		}
		return f
	}
	r.X = place(m.X, m.XFactor, auto.X, l.d.Width)
	r.Y = place(m.Y, m.YFactor, auto.Y, l.d.Height)
	r.Width = size(m.Width, m.WidthIsRight, r.X, auto.Width, l.d.Width)
	r.Height = size(m.Height, m.HeightIsBottom, r.Y, auto.Height, l.d.Height)
	return r
}

// TitleText returns the text of the chart title as it is shown, "" for a chart
// without one. An automatic title is the name of the only series, else "Chart
// Title".
func (c *Chart) TitleText() string {
	if c.Title == nil {
		return ""
	}
	if c.Title.Text != "" {
		return c.Title.Text
	}
	var names []string
	for _, g := range c.Groups {
		for _, s := range g.Series {
			names = append(names, s.Name)
			if len(names) > 1 {
				return "Chart Title"
			}
		}
	}
	if len(names) == 1 && names[0] != "" {
		return names[0]
	}
	return "Chart Title"
}

func (l *layouter) title(rest Rect) Rect {
	t := l.c.Title
	if t == nil {
		return rest
	}
	st := l.textOf(elTitle, t.Font)
	lines := l.wrap(l.c.TitleText(), st, float64(l.d.Width*0.8), 8)
	w, h := l.block(lines, st)
	box := Rect{(l.d.Width - w) / 2, rest.Y, w, h}
	if t.Layout != nil {
		box = l.manual(t.Layout, box)
		// A title takes the size of its text wherever it is put.
		box.Width, box.Height = w, h
	}
	l.frame(elTitle, t.Format, box)
	l.lines(lines, st, box.X+float64(box.Width/2), box.Y)
	l.d.Title = &box
	if !t.Overlay && t.Layout == nil {
		used := min(rest.Height, h+pad)
		rest.Y += used
		rest.Height -= used
	}
	return rest
}

// frame draws the box of a title or legend when its format asks for one.
func (l *layouter) frame(e element, f *Format, box Rect) {
	def := l.el(e)
	var fill drawing.Fill
	if f != nil {
		fill = f.Fill
	}
	l.draw(rectPath(box.X, box.Y, box.Width, box.Height), l.paint(fill, def.fill), l.stroke(f, def.line, 0.75))
}

// ---- the legend ----

type entry struct {
	name   string
	fill   *Paint
	stroke *Stroke
	// line draws the key as a line with the marker rather than a box.
	line   bool
	marker *markerStyle
}

func (l *layouter) entries() []entry {
	var out []entry
	const limit = 512
	groups := l.c.Groups
	if len(groups) == 0 {
		return nil
	}
	perPoint := func(g *Group) bool {
		switch g.Type {
		case Pie, Doughnut, OfPie:
			return true
		case Surface:
			return false
		}
		return g.VaryColors && len(groups) == 1 && len(g.Series) == 1
	}
	if g := groups[0]; len(g.Series) > 0 && g.Type == Waterfall {
		for i, name := range []string{"Increase", "Decrease", "Total"} {
			v := l.color(i, 3)
			out = append(out, entry{name: name, fill: &Paint{Color: v}})
		}
		return out
	}
	if g := groups[0]; g.Type == Surface {
		return l.bandEntries(g)
	}
	if g := groups[0]; len(g.Series) > 0 && perPoint(g) {
		s := g.Series[0]
		names := categoryNames([]*Series{s})
		for i := range min(len(names), limit) {
			fill, stroke := l.pointStyle(g, s, i)
			out = append(out, entry{name: names[i], fill: fill, stroke: stroke})
		}
		return out
	}
	var trend []entry
	for _, g := range groups {
		series := orderedSeries(g)
		for _, s := range series {
			if len(out) >= limit {
				break
			}
			out = append(out, l.seriesKey(g, s))
			for _, t := range s.Trendlines {
				trend = append(trend, entry{name: trendName(t, s), line: true, stroke: l.stroke(t.Format, l.el(elTrendline).line, 0.75)})
			}
		}
	}
	return append(out, trend...)
}

// seriesKey is the legend key and name of a series.
func (l *layouter) seriesKey(g *Group, s *Series) entry {
	e := entry{name: seriesName(s)}
	if l.lineLike(g) {
		e.line, e.stroke = true, l.lineStroke(g, s)
		e.marker = l.marker(g, s, nil)
	} else {
		e.fill, e.stroke = l.seriesStyle(g, s)
	}
	return e
}

func (l *layouter) legend(rest Rect) Rect {
	lg := l.c.Legend
	if lg == nil {
		return rest
	}
	st := l.textOf(elLegend, lg.Text)
	all := l.entries()
	var entries []entry
	for i, e := range all {
		if !slices.Contains(lg.DeletedEntries, i) {
			entries = append(entries, e)
		}
	}
	if len(entries) == 0 {
		return rest
	}
	// Stacked series are listed from the top of the stack in a side legend.
	if g := l.c.Groups; len(g) == 1 && g[0].Grouping != Standard && g[0].Type != Bar && len(all) == len(g[0].Series) &&
		lg.Position != "top" && lg.Position != "bottom" {
		slices.Reverse(entries)
	}
	line := l.lineHeight(st)
	key := float64(st.size * 0.55)
	for _, e := range entries {
		if e.line {
			key = float64(st.size * 1.8)
			break
		}
	}
	const gap, between = 4.0, 12.0
	widths := make([]float64, len(entries))
	widest := 0.0
	for i, e := range entries {
		widths[i] = key + gap + l.width(e.name, st)
		widest = max(widest, widths[i])
	}
	side := lg.Position != "top" && lg.Position != "bottom"
	var box Rect
	var rows [][]int
	arrange := func(width float64) {
		rows = rows[:0]
		used := 0.0
		for i := range entries {
			if len(rows) == 0 || used+between+widths[i] > width {
				rows = append(rows, nil)
				used = widths[i]
			} else {
				used += between + widths[i]
			}
			rows[len(rows)-1] = append(rows[len(rows)-1], i)
		}
	}
	column := func() {
		rows = rows[:0]
		for i := range entries {
			rows = append(rows, []int{i})
		}
	}
	rowWidth := func(row []int) float64 {
		w := -between
		for _, i := range row {
			w += widths[i] + between
		}
		return w
	}
	if lg.Layout != nil && lg.Layout.Width.Set && lg.Layout.Height.Set {
		box = l.manual(lg.Layout, rest)
		if box.Height > box.Width/2 {
			column()
		} else {
			arrange(box.Width)
		}
	} else {
		if side {
			column()
			w := min(widest+gap, float64(l.d.Width*0.4))
			h := min(rest.Height, float64(float64(len(rows))*line)+gap)
			box = Rect{rest.right() - w, rest.Y + float64((rest.Height-h)/2), w, h}
			if lg.Position == "left" {
				box.X = rest.X
			}
			if lg.Position == "topRight" {
				box.Y = rest.Y
			}
		} else {
			arrange(rest.Width)
			w := 0.0
			for _, r := range rows {
				w = max(w, rowWidth(r))
			}
			w = min(w+gap, rest.Width)
			h := min(float64(rest.Height*0.5), float64(float64(len(rows))*line)+gap)
			box = Rect{rest.X + float64((rest.Width-w)/2), rest.bottom() - h, w, h}
			if lg.Position == "top" {
				box.Y = rest.Y
			}
		}
		if lg.Layout != nil {
			box = l.manual(lg.Layout, box)
		}
	}
	l.frame(elLegend, lg.Format, box)
	// Entries are spread over a box that is taller than they need.
	step := line
	if n := len(rows); n > 0 {
		step = max(line, min(float64(line*1.8), box.Height/float64(n)))
	}
	y := box.Y + max(0, (box.Height-float64(step*float64(len(rows))))/2)
	for _, row := range rows {
		if y+line > box.bottom()+float64(step/2) {
			break
		}
		x := box.X + max(0, (box.Width-rowWidth(row))/2)
		if side {
			x = box.X + gap/2
		}
		mid := y + float64(step/2)
		for _, i := range row {
			e := entries[i]
			if e.line {
				l.segment(x, mid, x+key, mid, e.stroke)
				if e.marker != nil {
					l.drawMarker(e.marker, x+float64(key/2), mid)
				}
			} else {
				l.rect(x, mid-float64(float64(st.size*0.55)/2), float64(st.size*0.55), float64(st.size*0.55), e.fill, e.stroke)
			}
			w := l.width(e.name, st)
			l.text(e.name, st, x+key+gap+float64(w/2), mid, 0)
			x += widths[i] + between
		}
		y += step
	}
	l.d.Legend = &box
	if !lg.Overlay && (lg.Layout == nil || !lg.Layout.X.Set) {
		switch {
		case lg.Position == "left":
			used := min(rest.Width, box.Width+pad)
			rest.X += used
			rest.Width -= used
		case lg.Position == "top":
			used := min(rest.Height, box.Height+pad)
			rest.Y += used
			rest.Height -= used
		case lg.Position == "bottom":
			rest.Height = max(0, rest.Height-box.Height-pad)
		default:
			rest.Width = max(0, rest.Width-box.Width-pad)
		}
	}
	return rest
}

// ---- the plot ----

func (l *layouter) plot(rest Rect) {
	if len(l.c.Groups) == 0 {
		return
	}
	first := l.c.Groups[0].Type
	outer := rest
	m := l.c.PlotLayout
	manualBox := m != nil && m.Width.Set && m.Height.Set
	if manualBox {
		outer = l.manual(m, rest)
	}
	// fixed reports that outer is the inner plot area itself.
	fixed := manualBox && m.Inner
	switch first {
	case Pie, Doughnut, OfPie:
		l.pie(outer)
	case Radar:
		l.radar(outer)
	case Funnel:
		l.funnel(outer, fixed)
	case Treemap:
		l.treemap(outer)
	case Sunburst:
		l.sunburst(outer)
	case RegionMap, Unknown:
		l.placeholder(outer)
	default:
		l.cartesian(outer, fixed)
	}
}

// background draws the plot area and records its box.
func (l *layouter) background(r Rect) {
	l.d.PlotArea = r
	def := l.el(elPlotArea)
	var fill drawing.Fill
	f := l.c.PlotFormat
	if f != nil {
		fill = f.Fill
	}
	l.draw(rectPath(r.X, r.Y, r.Width, r.Height), l.paint(fill, def.fill), l.stroke(f, def.line, 0.75))
}

func (l *layouter) placeholder(r Rect) {
	l.background(r)
	what := "This chart type is not drawn."
	if l.c.Groups[0].Type == RegionMap {
		what = "Map charts are not drawn."
	}
	l.note(what)
	gray := l.c.scheme("tx1", 25000, 75000)
	l.draw(rectPath(r.X, r.Y, r.Width, r.Height), nil, &Stroke{Color: gray, Width: 0.75})
	l.lines(l.wrap(what, l.base, r.Width-2*pad, 3), l.base, r.X+float64(r.Width/2), r.Y+float64(r.Height/2)-float64(l.lineHeight(l.base)/2))
}

// ---- series ----

func orderedSeries(g *Group) []*Series {
	out := slices.Clone(g.Series)
	slices.SortStableFunc(out, func(a, b *Series) int { return a.Order - b.Order })
	return out
}

func seriesName(s *Series) string {
	if s.HasName {
		return s.Name
	}
	return "Series" + itoa(s.Index+1)
}

// categoryNames returns the labels of the categories that the series share.
func categoryNames(series []*Series) []string {
	n := 0
	var from *Data
	for _, s := range series {
		n = max(n, s.Values.Len())
		if from == nil && s.Categories.Len() > 0 {
			from = s.Categories
		}
	}
	if from != nil {
		n = max(n, from.Len())
	}
	out := make([]string, n)
	for i := range out {
		switch {
		case from == nil:
			out[i] = itoa(i + 1)
		case i >= from.Len():
		case from.Numeric:
			if v := from.Numbers[i]; !math.IsNaN(v) {
				out[i] = general(v)
			}
		default:
			out[i] = from.Strings[i]
		}
	}
	return out
}

func (s *Series) value(i int) float64 {
	if i < 0 || s.Values == nil || !s.Values.Numeric || i >= len(s.Values.Numbers) {
		return math.NaN()
	}
	return s.Values.Numbers[i]
}

// overrides indexes the point overrides of a series.
func overrides(s *Series) map[int]*DataPoint {
	m := make(map[int]*DataPoint, len(s.Points))
	for _, p := range s.Points {
		m[p.Index] = p
	}
	return m
}

// seriesStyle is the fill and outline of an area of a series.
func (l *layouter) seriesStyle(g *Group, s *Series) (*Paint, *Stroke) {
	def := l.point(elDataPoint, s.Index, l.nseries)
	var fill drawing.Fill
	if s.Format != nil {
		fill = s.Format.Fill
	}
	return l.paint(fill, def.fill), l.stroke(s.Format, def.line, 0.75)
}

// pointStyle is the style of the i-th point of a series.
func (l *layouter) pointStyle(g *Group, s *Series, i int) (*Paint, *Stroke) {
	var p *DataPoint
	if j := slices.IndexFunc(s.Points, func(p *DataPoint) bool { return p.Index == i }); j >= 0 {
		p = s.Points[j]
	}
	return l.styleOf(g, s, p, i)
}

func (l *layouter) styleOf(g *Group, s *Series, p *DataPoint, i int) (*Paint, *Stroke) {
	index, count := s.Index, l.nseries
	if g.VaryColors {
		index, count = i, s.Values.Len()
	}
	def := l.point(elDataPoint, index, count)
	var fill drawing.Fill
	f := s.Format
	if f != nil {
		fill = f.Fill
	}
	if p != nil && p.Format != nil {
		if p.Format.Fill.Kind != drawing.FillUnset {
			fill = p.Format.Fill
		}
		if p.Format.HasLine {
			f = p.Format
		}
	}
	stroke := l.stroke(f, def.line, 0.75)
	// Without a style, slices are set apart by a line of the background.
	if stroke == nil && l.c.Style == 0 && l.c.parts.entries == nil && (g.Type == Pie || g.Type == Doughnut || g.Type == OfPie) && (f == nil || !f.HasLine) {
		stroke = &Stroke{Color: l.c.scheme("bg1", 0, 0), Width: 0.75}
	}
	return l.paint(fill, def.fill), stroke
}

// lineLike reports that a series of the group is drawn as a line or points.
func (l *layouter) lineLike(g *Group) bool {
	switch g.Type {
	case Line, Scatter, Stock:
		return true
	case Radar:
		return g.Style != "filled"
	}
	return false
}

func (l *layouter) lineStroke(g *Group, s *Series) *Stroke {
	// Stock charts, and scatter charts of markers only, join no points unless
	// the series says how.
	if g.Type == Stock || g.Type == Scatter && (g.Style == "marker" || g.Style == "none") {
		return l.stroke(s.Format, nil, 2.25)
	}
	def := l.point(elDataPointLine, s.Index, l.nseries).line
	if s.Format != nil && s.Format.Fill.Kind == drawing.SolidFill {
		if v, ok := l.c.Color(s.Format.Fill.Color); ok {
			if def == nil {
				def = &Stroke{Width: 2.25}
			}
			def.Color = v
		}
	}
	return l.stroke(s.Format, def, 2.25)
}

// ---- markers ----

type markerStyle struct {
	symbol string
	size   float64
	fill   *Paint
	stroke *Stroke
}

var symbols = []string{"diamond", "square", "triangle", "x", "star", "circle", "plus"}

// marker returns how the points of a series are marked, nil for not at all.
func (l *layouter) marker(g *Group, s *Series, p *DataPoint) *markerStyle {
	m := s.Marker
	if p != nil && p.Marker != nil {
		m = p.Marker
	}
	// The marker of the style part is the default shape of markers that are
	// shown.
	layout := l.c.parts.marker
	shown := false
	switch g.Type {
	case Line:
		shown = g.Markers && m == nil || m != nil
	case Scatter:
		shown = g.Style != "line" && g.Style != "smooth" || m != nil
	case Radar:
		shown = g.Style == "marker" || m != nil
	case Stock:
		shown = m != nil
	}
	if !shown || m != nil && m.Symbol == "none" {
		return nil
	}
	out := &markerStyle{size: 5}
	if m != nil {
		out.symbol, out.size = m.Symbol, float64(m.Size)
	}
	if layout != nil && (m == nil || m.Symbol == "" || m.Symbol == "auto") {
		out.symbol, out.size = layout.Symbol, float64(layout.Size)
	}
	if out.symbol == "" || out.symbol == "auto" {
		out.symbol = symbols[max(s.Index, 0)%len(symbols)]
	}
	def := l.point(elDataPointMarker, s.Index, l.nseries)
	var fill drawing.Fill
	var format *Format
	if m != nil && m.Format != nil {
		format, fill = m.Format, m.Format.Fill
	}
	if p != nil && p.Format != nil && p.Format.Fill.Kind != drawing.FillUnset {
		fill = p.Format.Fill
	}
	out.fill, out.stroke = l.paint(fill, def.fill), l.stroke(format, def.line, 0.75)
	return out
}

func (l *layouter) drawMarker(m *markerStyle, x, y float64) {
	r := m.size / 2
	var p Path
	fill, stroke := m.fill, m.stroke
	poly := func(pts ...float64) {
		p.move(x+pts[0], y+pts[1])
		for i := 2; i+1 < len(pts); i += 2 {
			p.line(x+pts[i], y+pts[i+1])
		}
		p.close()
	}
	cross := func(pts ...float64) {
		for i := 0; i+3 < len(pts); i += 4 {
			p.move(x+pts[i], y+pts[i+1])
			p.line(x+pts[i+2], y+pts[i+3])
		}
		fill = nil
		if stroke == nil && m.fill != nil {
			stroke = &Stroke{Color: m.fill.Color, Width: 0.75}
		}
	}
	switch m.symbol {
	case "square", "picture":
		poly(-r, -r, r, -r, r, r, -r, r)
	case "diamond":
		poly(0, -r, r, 0, 0, r, -r, 0)
	case "triangle":
		poly(0, -r, r, r, -r, r)
	case "x":
		cross(-r, -r, r, r, -r, r, r, -r)
	case "plus":
		cross(-r, 0, r, 0, 0, -r, 0, r)
	case "star":
		cross(-r, -r, r, r, -r, r, r, -r, 0, -r, 0, r)
	case "dash":
		poly(-r, -r/4, r, -r/4, r, r/4, -r, r/4)
	case "dot":
		poly(0, -r/4, r, -r/4, r, r/4, 0, r/4)
	default:
		p = circlePath(x, y, r)
	}
	l.draw(p, fill, stroke)
}
