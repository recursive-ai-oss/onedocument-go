package chart

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
)

// The most series a chart is given here, Excel's own limit.
const maxNewSeries = 255

// The most points that get a colour of their own.
const maxColoredPoints = 1024

// The ids of the axes of a new chart: the primary pair, the secondary pair and
// the series axis.
const (
	idX = 500000001 + iota
	idY
	idX2
	idY2
	idSeries
)

func invalidSpec(msg string) error {
	return diag.NewError(diag.ErrInvalid, "chart.spec", diag.Location{}, msg)
}

func unsupportedSpec(msg string) error {
	return diag.NewError(diag.ErrUnsupported, "chart.spec", diag.Location{}, msg)
}

// Marshal writes the c:chartSpace part of a new chart (ECMA-376 Part 1,
// 21.2). References are written as they stand, with the cells given beside
// them as their cache; values without a reference are written into the chart.
// The hubs do this and everything else a chart in a file needs; Marshal is for
// code that builds packages itself. [Read] reads the result.
//
// It fails with [diag.ErrInvalid] for a Spec that describes no chart, and with
// [diag.ErrUnsupported] for the types of extended charts. It uses the option
// [AsStrict].
func Marshal(s Spec, opts ...Option) ([]byte, error) {
	w, err := newWriter(s, opts...)
	if err != nil {
		return nil, err
	}
	return w.part(""), nil
}

// writer holds a checked Spec with every series' type settled.
type writer struct {
	s      Spec
	series []SeriesSpec
	types  []Type // the type of each series
	strict bool
	first  int // the index of the first series, where series join a chart
}

func circularType(t Type) bool { return t == Pie || t == Doughnut || t == OfPie }
func pointsType(t Type) bool   { return t == Scatter || t == Bubble }

func knownType(t Type) bool {
	switch t {
	case Column, Bar, Line, Area, Pie, Doughnut, OfPie, Scatter, Bubble, Radar, Stock, Surface:
		return true
	}
	return false
}

func oneOf(v string, list ...string) bool { return v == "" || slices.Contains(list, v) }

func newWriter(s Spec, opts ...Option) (*writer, error) {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	if s.Type == "" {
		s.Type = Column
	}
	if len(s.Series) == 0 {
		return nil, invalidSpec("a chart needs a series")
	}
	if len(s.Series) > maxNewSeries {
		return nil, invalidSpec("a chart has at most 255 series")
	}
	w := &writer{s: s, series: s.Series, strict: cfg.strict}
	stock := 0
	primary := false
	for i := range s.Series {
		ser := &s.Series[i]
		t := ser.Type
		if t == "" {
			t = s.Type
		}
		if !knownType(t) {
			return nil, unsupportedSpec("charts of type " + strconv.Quote(string(t)) + " cannot be made")
		}
		w.types = append(w.types, t)
		if t == Stock {
			stock++
		}
		primary = primary || !ser.Secondary
		if err := checkSeries(ser, t); err != nil {
			return nil, err
		}
		if ser.Values.isZero() {
			return nil, invalidSpec("series " + strconv.Itoa(i+1) + " has no values")
		}
		if t == Bubble && ser.Sizes.isZero() {
			return nil, invalidSpec("a bubble series needs sizes")
		}
		if circularType(t) && ser.Secondary {
			return nil, invalidSpec("a pie has no secondary axis")
		}
	}
	if !primary {
		return nil, invalidSpec("a chart needs a series on the primary axes")
	}
	combined := false
	for _, t := range w.types {
		combined = combined || t != w.types[0]
	}
	if combined {
		for _, t := range w.types {
			if t != Column && t != Line && t != Area && t != Scatter && t != Stock {
				return nil, invalidSpec("only column, line, area, scatter and stock series can be combined")
			}
		}
		if s.ThreeD {
			return nil, invalidSpec("3-D charts cannot be combined")
		}
	}
	if stock != 0 && stock != 3 && stock != 4 {
		return nil, invalidSpec("a stock chart has 3 series (high, low, close) or 4 (open, high, low, close)")
	}
	if s.ThreeD {
		switch w.types[0] {
		case Column, Bar, Line, Area, Pie, Surface:
		default:
			return nil, invalidSpec("there is no 3-D form of a " + string(w.types[0]) + " chart")
		}
	}
	if s.Depth && (!s.ThreeD || w.types[0] != Column || s.Grouping != "" && s.Grouping != Standard) {
		return nil, invalidSpec("Depth is for unstacked 3-D column charts")
	}
	switch s.Grouping {
	case "", Standard:
	case Stacked, PercentStacked:
		if !slices.ContainsFunc(w.types, func(t Type) bool { return t == Column || t == Bar || t == Line || t == Area }) {
			return nil, invalidSpec("only bar, column, line and area charts stack")
		}
	default:
		return nil, invalidSpec("unknown grouping")
	}
	switch {
	case !oneOf(string(s.Legend), "none", "right", "left", "top", "bottom", "topRight"):
		return nil, invalidSpec("unknown legend position")
	case !oneOf(string(s.Blanks), "gap", "zero", "span"):
		return nil, invalidSpec("unknown way of plotting blanks")
	case w.types[0] == Scatter && !oneOf(string(s.Style), "marker", "line", "lineMarker", "smooth", "smoothMarker"),
		w.types[0] == Radar && !oneOf(string(s.Style), "standard", "marker", "filled"):
		return nil, invalidSpec("unknown style")
	case s.FirstSliceAngle < 0 || s.FirstSliceAngle > 360:
		return nil, invalidSpec("a first slice angle is 0 to 360")
	case s.HoleSize < 0 || s.HoleSize > 90:
		return nil, invalidSpec("a hole size is 1 to 90 percent")
	case s.BubbleScale < 0 || s.BubbleScale > 300:
		return nil, invalidSpec("a bubble scale is 0 to 300 percent")
	}
	if v, ok := s.GapWidth.Get(); ok && (v < 0 || v > 500) {
		return nil, invalidSpec("a gap width is 0 to 500")
	}
	if v, ok := s.Overlap.Get(); ok && (v < -100 || v > 100) {
		return nil, invalidSpec("an overlap is -100 to 100")
	}
	for _, a := range []*AxisSpec{&s.XAxis, &s.YAxis, &s.SecondaryXAxis, &s.SecondaryYAxis} {
		if err := checkAxis(a); err != nil {
			return nil, err
		}
	}
	if err := checkLabels(s.Labels); err != nil {
		return nil, err
	}
	return w, nil
}

func checkSeries(s *SeriesSpec, t Type) error {
	if s.Values.Texts != nil || s.Sizes.Texts != nil {
		return invalidSpec("values and sizes are numbers")
	}
	if v := s.Explosion.Or(0); v < 0 || v > 400 {
		return invalidSpec("an explosion is 0 to 400 percent")
	}
	if err := checkMarker(s.Marker); err != nil {
		return err
	}
	if err := checkLabels(s.Labels); err != nil {
		return err
	}
	for _, p := range s.Points {
		if p == nil || p.Index < 0 || p.Index >= maxPoints {
			return invalidSpec("a point needs an index")
		}
		if err := checkMarker(p.Marker); err != nil {
			return err
		}
	}
	if len(s.Trendlines) > 0 && (circularType(t) || t == Radar || t == Surface || t == Stock) {
		return invalidSpec("a " + string(t) + " series has no trend lines")
	}
	for _, l := range s.Trendlines {
		if l == nil || !oneOf(l.Type, "linear", "log", "exp", "power", "poly", "movingAvg") ||
			l.Order != 0 && (l.Order < 2 || l.Order > 6) || l.Period < 0 || l.Period == 1 || l.Period > 255 ||
			!finite(l.Forward, l.Backward) || l.Forward < 0 || l.Backward < 0 || !finiteOpt(l.Intercept) {
			return invalidSpec("not a trend line: the type is linear, log, exp, power, poly (order 2 to 6) or movingAvg (period 2 to 255)")
		}
	}
	if len(s.ErrorBars) > 0 && (circularType(t) || t == Radar || t == Surface || t == Stock) {
		return invalidSpec("a " + string(t) + " series has no error bars")
	}
	if len(s.ErrorBars) > 2 || len(s.ErrorBars) == 2 && !pointsType(t) && t != Area {
		return invalidSpec("a series has one set of error bars, or two on scatter, bubble and area series")
	}
	for _, e := range s.ErrorBars {
		if e == nil || !oneOf(e.Direction, "x", "y") || !oneOf(e.BarType, "both", "plus", "minus") ||
			!oneOf(e.ValueType, "fixedVal", "percentage", "stdDev", "stdErr", "cust") || !finite(e.Value) {
			return invalidSpec("not error bars")
		}
	}
	return nil
}

func checkMarker(m *Marker) error {
	if m != nil && (!oneOf(m.Symbol, "circle", "dash", "diamond", "dot", "none", "plus", "square", "star", "triangle", "x", "auto") ||
		m.Size != 0 && (m.Size < 2 || m.Size > 72)) {
		return invalidSpec("not a marker: an unknown symbol, or a size outside 2 to 72")
	}
	return nil
}

func checkLabels(l *Labels) error {
	const bad = "unknown data label position"
	position := func(p string) bool {
		return oneOf(p, "bestFit", "b", "ctr", "inBase", "inEnd", "l", "outEnd", "r", "t")
	}
	if l == nil {
		return nil
	}
	if !position(l.Position) {
		return invalidSpec(bad)
	}
	for _, p := range l.Points {
		if p == nil || p.Index < 0 || p.Index >= maxPoints || !position(p.Position) {
			return invalidSpec("not a label of a point")
		}
	}
	return nil
}

func finite(v ...float64) bool {
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return false
		}
	}
	return true
}

func finiteOpt(o drawing.Opt[float64]) bool {
	v, ok := o.Get()
	return !ok || finite(v)
}

func checkAxis(a *AxisSpec) error {
	for _, o := range []drawing.Opt[float64]{a.Min, a.Max, a.MajorUnit, a.MinorUnit, a.CrossesAt} {
		if !finiteOpt(o) {
			return invalidSpec("an axis value is not a number")
		}
	}
	for _, o := range []drawing.Opt[float64]{a.MajorUnit, a.MinorUnit} {
		if v, ok := o.Get(); ok && v <= 0 {
			return invalidSpec("an axis unit is positive")
		}
	}
	lo, okLo := a.Min.Get()
	hi, okHi := a.Max.Get()
	switch {
	case okLo && okHi && lo >= hi:
		return invalidSpec("an axis minimum is below its maximum")
	case a.LogBase.Or(0) != 0 && !(a.LogBase.Value >= 2 && a.LogBase.Value <= 1000):
		return invalidSpec("a log base is 2 to 1000")
	case !oneOf(string(a.Position), "left", "right", "top", "bottom"):
		return invalidSpec("unknown axis position")
	case !oneOf(string(a.Crosses), "autoZero", "min", "max"):
		return invalidSpec("unknown axis crossing")
	case !oneOf(string(a.MajorTickMark), "none", "in", "out", "cross") || !oneOf(string(a.MinorTickMark), "none", "in", "out", "cross"):
		return invalidSpec("unknown tick mark")
	case !oneOf(string(a.LabelPosition), "nextTo", "low", "high", "none"):
		return invalidSpec("unknown label position")
	case a.LabelSkip.Or(0) < 0:
		return invalidSpec("a label skip is not negative")
	}
	return nil
}

// ---- XML ----

// tag is <c:name val="v"/>.
func tag(name, v string) string { return "<c:" + name + ` val="` + escape(v) + `"/>` }

func intTag(name string, v int) string { return tag(name, strconv.Itoa(v)) }

func floatTag(name string, v float64) string { return tag(name, numberText(v)) }

func boolTag(name string, v bool) string {
	if v {
		return tag(name, "1")
	}
	return tag(name, "0")
}

// wrap is <c:name>inner</c:name>.
func wrap(name, inner string) string { return "<c:" + name + ">" + inner + "</c:" + name + ">" }

func is(o drawing.Opt[bool]) bool {
	v, _ := o.Get()
	return v
}

func or(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// spPr is the c:spPr of a format, "" for none.
func spPrXML(f *Format) string {
	if f == nil {
		return ""
	}
	inner := f.Fill.XML()
	if f.HasLine {
		inner += f.Line.XML()
	}
	return wrap("spPr", inner)
}

// muted is the text colour mixed with the background, keeping pct thousandths
// of a percent of the text colour.
func muted(pct int32) drawing.Color {
	return drawing.ThemeColorRef("tx1").With(drawing.OpLumMod, pct).With(drawing.OpLumOff, 100000-pct)
}

func hairline(c drawing.Color) drawing.Line {
	return drawing.Line{Width: drawing.Set(drawing.EMU(9525)), Fill: drawing.Solid(c)}
}

var noLine = drawing.Line{Fill: drawing.Fill{Kind: drawing.NoFill}}

// seriesColor is the theme colour a series or slice takes: the accents in
// turn, then darker and lighter rounds of them.
func seriesColor(i int) drawing.Color {
	c := drawing.ThemeColorRef("accent" + strconv.Itoa(i%6+1))
	switch i / 6 % 4 {
	case 1:
		c = c.With(drawing.OpLumMod, 60000)
	case 2:
		c = c.With(drawing.OpLumMod, 80000).With(drawing.OpLumOff, 20000)
	case 3:
		c = c.With(drawing.OpLumMod, 80000)
	}
	return c
}

// textXML is a c:txPr.
func textXML(f TextFormat) string {
	var b strings.Builder
	b.WriteString("<c:txPr><a:bodyPr")
	if r, ok := f.Rotation.Get(); ok {
		b.WriteString(` rot="` + strconv.Itoa(int(r)) + `" vert="horz"`)
	}
	b.WriteString("/><a:lstStyle/><a:p><a:pPr>" + runXML("defRPr", f) + `</a:pPr><a:endParaRPr lang="en-US"/></a:p></c:txPr>`)
	return b.String()
}

func runXML(name string, f TextFormat) string {
	var b strings.Builder
	b.WriteString("<a:" + name)
	if v, ok := f.Size.Get(); ok && v >= 1 && v <= 4000 {
		b.WriteString(` sz="` + strconv.Itoa(int(math.Round(v*100))) + `"`)
	}
	flag := func(attr string, o drawing.Opt[bool]) {
		if v, ok := o.Get(); ok {
			b.WriteString(" " + attr + `="` + map[bool]string{false: "0", true: "1"}[v] + `"`)
		}
	}
	flag("b", f.Bold)
	flag("i", f.Italic)
	b.WriteString(">")
	if f.Color.IsSet() {
		b.WriteString("<a:solidFill>" + f.Color.XML() + "</a:solidFill>")
	}
	if f.Font != "" {
		b.WriteString(`<a:latin typeface="` + escape(f.Font) + `"/>`)
	}
	b.WriteString("</a:" + name + ">")
	return b.String()
}

// merged lays the properties that over sets on top of base.
func merged(base TextFormat, over *TextFormat) TextFormat {
	if over == nil {
		return base
	}
	if _, ok := over.Size.Get(); ok {
		base.Size = over.Size
	}
	if _, ok := over.Bold.Get(); ok {
		base.Bold = over.Bold
	}
	if _, ok := over.Italic.Get(); ok {
		base.Italic = over.Italic
	}
	if over.Color.IsSet() {
		base.Color = over.Color
	}
	if over.Font != "" {
		base.Font = over.Font
	}
	if _, ok := over.Rotation.Get(); ok {
		base.Rotation = over.Rotation
	}
	return base
}

// richXML is the c:tx of typed text.
func richXML(text string) string {
	var b strings.Builder
	b.WriteString("<c:tx><c:rich><a:bodyPr/><a:lstStyle/>")
	for line := range strings.SplitSeq(text, "\n") {
		b.WriteString(`<a:p><a:pPr><a:defRPr/></a:pPr><a:r><a:rPr lang="en-US"/><a:t>` + escape(line) + "</a:t></a:r></a:p>")
	}
	b.WriteString("</c:rich></c:tx>")
	return b.String()
}

func refXML(kind, ref, cache string) string {
	return wrap(kind, wrap("f", escape(ref))+cache)
}

// dataXML is the content of c:cat, c:val and their like. numeric says what
// a reference without cells holds.
func dataXML(v Values, numeric bool) string {
	switch {
	case v.Texts != nil:
		numeric = false
	case v.Numbers != nil:
		numeric = true
	}
	name, body := "str", ""
	if numeric {
		name, body = "num", wrap("formatCode", escape(or(v.FormatCode, "General")))
	}
	body += intTag("ptCount", v.len())
	if numeric {
		body += (&Data{Numbers: v.Numbers}).points("c:", nil, true)
	} else {
		body += (&Data{}).points("c:", append([]string{}, v.Texts...), true)
	}
	if v.Ref == "" {
		return wrap(name+"Lit", body)
	}
	cache := ""
	if v.Numbers != nil || v.Texts != nil {
		cache = wrap(name+"Cache", body)
	}
	return refXML(name+"Ref", v.Ref, cache)
}

// nameXML is the c:tx of a series, "" for one without a name.
func nameXML(name, ref string) string {
	switch {
	case ref != "":
		cache := ""
		if name != "" {
			cache = wrap("strCache", intTag("ptCount", 1)+`<c:pt idx="0">`+wrap("v", escape(name))+`</c:pt>`)
		}
		return wrap("tx", refXML("strRef", ref, cache))
	case name != "":
		return wrap("tx", wrap("v", escape(name)))
	}
	return ""
}

// filled reports a series whose colour fills a shape rather than a line.
func (w *writer) filled(t Type) bool {
	switch t {
	case Line, Scatter, Stock:
		return t == Line && w.s.ThreeD
	case Radar:
		return w.s.Style == "filled"
	}
	return true
}

func (w *writer) vary() bool {
	if v, ok := w.s.VaryColors.Get(); ok {
		return v
	}
	return circularType(w.types[0])
}

// seriesFormat is the c:spPr of the i-th series.
func (w *writer) seriesFormat(i int) string {
	s, t := &w.series[i], w.types[i]
	if s.Format != nil {
		return spPrXML(s.Format)
	}
	// A surface takes the colours of its bands.
	if t == Surface && !s.Color.IsSet() {
		return ""
	}
	colour := s.Color
	if !colour.IsSet() {
		colour = seriesColor(w.first + i)
	}
	switch {
	case t == Stock, t == Scatter && or(string(w.s.Style), "marker") == "marker":
		return spPrXML(&Format{Line: drawing.Line{Width: drawing.Set(drawing.EMU(19050)), Fill: drawing.Fill{Kind: drawing.NoFill}}, HasLine: true})
	case circularType(t):
		f := &Format{Line: drawing.Line{Width: drawing.Set(drawing.EMU(19050)), Fill: drawing.Solid(drawing.ThemeColorRef("lt1"))}, HasLine: true}
		if s.Color.IsSet() || !w.vary() {
			f.Fill = drawing.Solid(colour)
		}
		return spPrXML(f)
	case !w.filled(t):
		return spPrXML(&Format{Line: drawing.Line{Width: drawing.Set(drawing.EMU(28575)), Cap: drawing.Set("rnd"),
			Fill: drawing.Solid(colour), Join: drawing.Set("round")}, HasLine: true})
	case t == Bubble:
		colour = colour.With(drawing.OpAlpha, 75000)
	}
	if w.vary() && !s.Color.IsSet() {
		return ""
	}
	// A 3-D line is a ribbon; its line shows where it is drawn flat.
	if t == Line {
		return spPrXML(&Format{Fill: drawing.Solid(colour), Line: hairline(colour), HasLine: true})
	}
	return spPrXML(&Format{Fill: drawing.Solid(colour), Line: noLine, HasLine: true})
}

func markerXML(m *Marker) string {
	inner := tag("symbol", or(m.Symbol, "circle"))
	if m.Size != 0 {
		inner += intTag("size", m.Size)
	}
	return wrap("marker", inner+spPrXML(m.Format))
}

// marker is the c:marker of the i-th series, a line, scatter or radar one.
func (w *writer) marker(i int) string {
	s, t := &w.series[i], w.types[i]
	if s.Marker != nil {
		m := *s.Marker
		if m.Format == nil && m.Symbol != "none" {
			m.Format = w.markerFormat(i)
		}
		return markerXML(&m)
	}
	var shown bool
	switch t {
	case Line:
		shown = w.s.Markers
	case Scatter:
		style := or(string(w.s.Style), "marker")
		shown = style == "marker" || style == "lineMarker" || style == "smoothMarker"
	case Radar:
		shown = w.s.Style == "marker"
	case Stock:
		// The close of a high-low-close chart is a dot.
		if n := w.count(Stock); n == 3 && i == w.last(Stock) {
			return markerXML(&Marker{Symbol: "dot", Size: 7, Format: w.markerFormat(i)})
		}
	}
	if !shown {
		return `<c:marker><c:symbol val="none"/></c:marker>`
	}
	return markerXML(&Marker{Symbol: "circle", Size: 5, Format: w.markerFormat(i)})
}

func (w *writer) markerFormat(i int) *Format {
	colour := w.series[i].Color
	if !colour.IsSet() {
		colour = seriesColor(w.first + i)
	}
	return &Format{Fill: drawing.Solid(colour), Line: hairline(colour), HasLine: true}
}

func (w *writer) count(t Type) int {
	n := 0
	for _, x := range w.types {
		if x == t {
			n++
		}
	}
	return n
}

func (w *writer) last(t Type) int {
	for i := len(w.types) - 1; i >= 0; i-- {
		if w.types[i] == t {
			return i
		}
	}
	return -1
}

func pointXML(p *DataPoint, t Type) string {
	inner := intTag("idx", p.Index)
	if t == Column || t == Bar || t == Bubble {
		inner += boolTag("invertIfNegative", p.InvertIfNegative)
	}
	if p.Marker != nil && (t == Line || t == Scatter || t == Radar) {
		inner += markerXML(p.Marker)
	}
	if t == Bubble {
		inner += boolTag("bubble3D", false)
	}
	if v, ok := p.Explosion.Get(); ok && circularType(t) {
		inner += intTag("explosion", max(0, min(v, 400)))
	}
	return wrap("dPt", inner+spPrXML(p.Format))
}

// pointFormat is the automatic look of the j-th point of a pie or doughnut.
func pointFormat(j int) *Format {
	return &Format{Fill: drawing.Solid(seriesColor(j)),
		Line: drawing.Line{Width: drawing.Set(drawing.EMU(19050)), Fill: drawing.Solid(drawing.ThemeColorRef("lt1"))}, HasLine: true}
}

// pointsXML is the c:dPt elements of the i-th series: those given and, where
// every point has its own colour, one for each point known.
func (w *writer) pointsXML(i int) string {
	s, t := &w.series[i], w.types[i]
	points := map[int]*DataPoint{}
	for _, p := range s.Points {
		points[p.Index] = p
	}
	if circularType(t) && w.vary() && s.Format == nil && !s.Color.IsSet() {
		for j := range min(s.Values.len(), maxColoredPoints) {
			p := DataPoint{Index: j}
			if old := points[j]; old != nil {
				p = *old
			}
			if p.Format == nil {
				p.Format = pointFormat(j)
			}
			points[j] = &p
		}
	}
	order := make([]int, 0, len(points))
	for j := range points {
		order = append(order, j)
	}
	slices.Sort(order)
	var b strings.Builder
	for _, j := range order {
		b.WriteString(pointXML(points[j], t))
	}
	return b.String()
}

// labelFlags are the booleans of a label, which show the value when none is
// asked for.
func labelFlags(l *Labels) string {
	value := l.Value || !l.Category && !l.SeriesName && !l.Percent && !l.LegendKey && !l.BubbleSize
	out := boolTag("showLegendKey", l.LegendKey) + boolTag("showVal", value) + boolTag("showCatName", l.Category) +
		boolTag("showSerName", l.SeriesName) + boolTag("showPercent", l.Percent) + boolTag("showBubbleSize", l.BubbleSize)
	if l.Separator != "" {
		out += wrap("separator", escape(l.Separator))
	}
	return out
}

func labelLook(l *Labels) string {
	out := ""
	if l.FormatCode != "" {
		out = `<c:numFmt formatCode="` + escape(l.FormatCode) + `" sourceLinked="0"/>`
	}
	out += spPrXML(l.Format)
	if l.Text != nil {
		out += textXML(*l.Text)
	}
	if l.Position != "" {
		out += tag("dLblPos", l.Position)
	}
	return out
}

func labelsXML(l *Labels) string {
	if l == nil {
		return ""
	}
	var b strings.Builder
	points := slices.Clone(l.Points)
	slices.SortStableFunc(points, func(a, c *PointLabel) int { return a.Index - c.Index })
	for _, p := range points {
		inner := intTag("idx", p.Index)
		switch {
		case p.Deleted:
			inner += boolTag("delete", true)
		default:
			if p.Rich != "" {
				inner += richXML(p.Rich)
			}
			inner += labelLook(&p.Labels) + labelFlags(&p.Labels)
		}
		b.WriteString(wrap("dLbl", inner))
	}
	if l.Deleted {
		b.WriteString(boolTag("delete", true))
	} else {
		b.WriteString(labelLook(l) + labelFlags(l))
	}
	return wrap("dLbls", b.String())
}

func trendlineXML(l *Trendline) string {
	out := ""
	if l.Name != "" {
		out += wrap("name", escape(l.Name))
	}
	if l.Format != nil {
		out += spPrXML(l.Format)
	} else {
		out += spPrXML(&Format{Line: drawing.Line{Width: drawing.Set(drawing.EMU(19050)), Fill: drawing.Solid(muted(65000)), Dash: drawing.Set("sysDash")}, HasLine: true})
	}
	kind := or(l.Type, "linear")
	out += tag("trendlineType", kind)
	if kind == "poly" {
		out += intTag("order", max(l.Order, 2))
	}
	if kind == "movingAvg" {
		out += intTag("period", max(l.Period, 2))
	}
	if l.Forward != 0 {
		out += floatTag("forward", l.Forward)
	}
	if l.Backward != 0 {
		out += floatTag("backward", l.Backward)
	}
	if v, ok := l.Intercept.Get(); ok {
		out += floatTag("intercept", v)
	}
	out += boolTag("dispRSqr", l.ShowRSquared) + boolTag("dispEq", l.ShowEquation)
	return wrap("trendline", out)
}

func errorBarsXML(e *ErrorBars, t Type) string {
	out := ""
	if e.Direction != "" || pointsType(t) {
		out += tag("errDir", or(e.Direction, "y"))
	}
	kind := or(e.ValueType, "fixedVal")
	out += tag("errBarType", or(e.BarType, "both")) + tag("errValType", kind) + boolTag("noEndCap", !e.EndCap)
	if kind == "cust" {
		if e.Plus != nil {
			out += wrap("plus", dataXML(Numbers(e.Plus...), true))
		}
		if e.Minus != nil {
			out += wrap("minus", dataXML(Numbers(e.Minus...), true))
		}
	} else if kind != "stdErr" {
		out += floatTag("val", e.Value)
	}
	if e.Format != nil {
		out += spPrXML(e.Format)
	} else {
		out += spPrXML(&Format{Line: hairline(muted(65000)), HasLine: true})
	}
	return wrap("errBars", out)
}

// categories are those of the i-th series.
func (w *writer) categories(i int) Values {
	s := &w.series[i]
	if pointsType(w.types[i]) && !s.XValues.isZero() {
		return s.XValues
	}
	if !s.Categories.isZero() {
		return s.Categories
	}
	return w.s.Categories
}

// seriesXML is the i-th c:ser, its children in the order of the schema's type
// for its chart (ECMA-376 Part 1, A.5.7).
func (w *writer) seriesXML(i int) string {
	s, t := &w.series[i], w.types[i]
	b := intTag("idx", w.first+i) + intTag("order", w.first+i) + nameXML(s.Name, s.NameRef) + w.seriesFormat(i)
	labels := s.Labels
	if labels == nil {
		labels = w.s.Labels
	}
	switch t {
	case Column, Bar:
		b += boolTag("invertIfNegative", is(s.InvertIfNegative))
	case Line, Scatter, Radar, Stock:
		if !(t == Line && w.s.ThreeD) && !(t == Radar && w.s.Style == "filled") {
			b += w.marker(i)
		}
	case Pie, Doughnut, OfPie:
		b += intTag("explosion", s.Explosion.Or(0))
	case Bubble:
		b += boolTag("invertIfNegative", is(s.InvertIfNegative))
	}
	if t != Surface {
		b += w.pointsXML(i) + labelsXML(labels)
	}
	for _, l := range s.Trendlines {
		b += trendlineXML(l)
	}
	for _, e := range s.ErrorBars {
		b += errorBarsXML(e, t)
	}
	cat := w.categories(i)
	xName, yName := "cat", "val"
	if pointsType(t) {
		xName, yName = "xVal", "yVal"
	}
	if !cat.isZero() {
		b += wrap(xName, dataXML(cat, pointsType(t)))
	}
	b += wrap(yName, dataXML(s.Values, true))
	switch t {
	case Line, Stock:
		b += boolTag("smooth", is(s.Smooth))
	case Scatter:
		b += boolTag("smooth", is(s.Smooth) || w.s.Style == "smooth" || w.s.Style == "smoothMarker")
	case Bubble:
		b += wrap("bubbleSize", dataXML(s.Sizes, true)) + boolTag("bubble3D", false)
	}
	return wrap("ser", b)
}

// group is one chart-type element: the series of one type on one pair of axes.
type group struct {
	t         Type
	secondary bool
	series    []int
	kept      string // series and labels there already, where the type of a chart changes
}

func (w *writer) groups() []*group {
	var out []*group
	for i, t := range w.types {
		sec := w.series[i].Secondary
		j := slices.IndexFunc(out, func(g *group) bool { return g.t == t && g.secondary == sec })
		if j < 0 {
			j = len(out)
			out = append(out, &group{t: t, secondary: sec})
		}
		out[j].series = append(out[j].series, i)
	}
	return out
}

// seriesAxis reports a chart with a third axis for its series.
func (w *writer) seriesAxis() bool {
	switch w.types[0] {
	case Surface:
		return true
	case Line:
		return w.s.ThreeD
	case Area:
		return w.s.ThreeD && or(string(w.s.Grouping), "standard") == "standard"
	case Column:
		return w.s.Depth
	}
	return false
}

func (w *writer) lineDecorations(g *group) (drop, highLow, upDown string) {
	line := spPrXML(&Format{Line: hairline(muted(35000)), HasLine: true})
	if w.s.DropLines {
		drop = wrap("dropLines", line)
	}
	if w.s.HighLowLines || g.t == Stock {
		highLow = wrap("hiLowLines", spPrXML(&Format{Line: hairline(muted(75000)), HasLine: true}))
	}
	if w.s.UpDownBars || g.t == Stock && len(g.series) == 4 {
		bar := func(name string, fill drawing.Color) string {
			return wrap(name, spPrXML(&Format{Fill: drawing.Solid(fill), Line: hairline(muted(65000)), HasLine: true}))
		}
		upDown = wrap("upDownBars", intTag("gapWidth", 150)+bar("upBars", drawing.ThemeColorRef("lt1"))+
			bar("downBars", muted(65000)))
	}
	return
}

func (w *writer) groupXML(g *group) string {
	var sers strings.Builder
	for _, i := range g.series {
		sers.WriteString(w.seriesXML(i))
	}
	series := sers.String() + g.kept
	ids := intTag("axId", idX) + intTag("axId", idY)
	if g.secondary {
		ids = intTag("axId", idX2) + intTag("axId", idY2)
	}
	if w.seriesAxis() {
		ids += intTag("axId", idSeries)
	}
	stacked := w.s.Grouping == Stacked || w.s.Grouping == PercentStacked
	grouping := or(string(w.s.Grouping), "standard")
	vary := boolTag("varyColors", w.vary())
	drop, highLow, upDown := w.lineDecorations(g)
	gap, overlap := 150, 0
	if stacked {
		overlap = 100
	} else if !w.s.ThreeD {
		gap, overlap = 219, -27
	}
	if v, ok := w.s.GapWidth.Get(); ok {
		gap = v
	}
	if v, ok := w.s.Overlap.Get(); ok {
		overlap = v
	}
	suffix := "Chart"
	if w.s.ThreeD {
		suffix = "3DChart"
	}
	switch g.t {
	case Column, Bar:
		dir := "col"
		if g.t == Bar {
			dir = "bar"
		}
		if !stacked {
			grouping = "clustered"
			if w.s.Depth {
				grouping = "standard"
			}
		}
		out := tag("barDir", dir) + tag("grouping", grouping) + vary + series + intTag("gapWidth", gap)
		if w.s.ThreeD {
			out += tag("shape", "box")
		} else if overlap != 0 {
			out += intTag("overlap", overlap)
		}
		return wrap("bar"+suffix, out+ids)
	case Line:
		out := tag("grouping", grouping) + vary + series + drop
		if w.s.ThreeD {
			return wrap("line3DChart", out+ids)
		}
		return wrap("lineChart", out+highLow+upDown+boolTag("marker", true)+ids)
	case Area:
		return wrap("area"+suffix, tag("grouping", grouping)+vary+series+drop+ids)
	case Pie:
		if w.s.ThreeD {
			return wrap("pie3DChart", vary+series)
		}
		return wrap("pieChart", vary+series+intTag("firstSliceAng", w.s.FirstSliceAngle))
	case Doughnut:
		hole := w.s.HoleSize
		if hole == 0 {
			hole = 75
		}
		return wrap("doughnutChart", vary+series+intTag("firstSliceAng", w.s.FirstSliceAngle)+intTag("holeSize", hole))
	case OfPie:
		return wrap("ofPieChart", tag("ofPieType", "pie")+vary+series+intTag("gapWidth", 100)+intTag("secondPieSize", 75)+
			wrap("serLines", spPrXML(&Format{Line: hairline(muted(35000)), HasLine: true})))
	case Scatter:
		style := "lineMarker"
		if w.s.Style == "smooth" || w.s.Style == "smoothMarker" {
			style = "smoothMarker"
		}
		return wrap("scatterChart", tag("scatterStyle", style)+vary+series+ids)
	case Bubble:
		scale := w.s.BubbleScale
		if scale == 0 {
			scale = 100
		}
		return wrap("bubbleChart", vary+series+intTag("bubbleScale", scale)+boolTag("showNegBubbles", false)+ids)
	case Radar:
		style := "marker"
		if w.s.Style == "filled" {
			style = "filled"
		}
		return wrap("radarChart", tag("radarStyle", style)+vary+series+ids)
	case Stock:
		return wrap("stockChart", series+drop+highLow+upDown+ids)
	}
	// A surface: seen from above without ThreeD.
	name := "surfaceChart"
	if w.s.ThreeD {
		name = "surface3DChart"
	}
	return wrap(name, boolTag("wireframe", w.s.Wireframe)+series+ids)
}

// axisDef is one axis to be written.
type axisDef struct {
	kind      string // "catAx", "valAx", "dateAx" or "serAx"
	id, cross int
	position  string
	spec      AxisSpec
	grid      bool // major gridlines unless said otherwise
	line      bool // the axis line is drawn
	between   string
}

func (w *writer) axes() []axisDef {
	if circularType(w.types[0]) {
		return nil
	}
	secondary := false
	for _, s := range w.series {
		secondary = secondary || s.Secondary
	}
	points := !slices.ContainsFunc(w.types, func(t Type) bool { return !pointsType(t) })
	xPos, yPos, x2Pos, y2Pos := "bottom", "left", "top", "right"
	if w.types[0] == Bar {
		xPos, yPos, x2Pos, y2Pos = "left", "bottom", "right", "top"
	}
	date := false
	for i := range w.series {
		date = date || w.categories(i).Date
	}
	xKind := func(spec AxisSpec) string {
		switch {
		case points:
			return "valAx"
		case date && w.types[0] != Stock || spec.Date:
			return "dateAx"
		}
		return "catAx"
	}
	between := "between"
	if points {
		between = "midCat"
	}
	x, y := w.s.XAxis, w.s.YAxis
	out := []axisDef{
		{kind: xKind(x), id: idX, cross: idY, position: xPos, spec: x, grid: points, line: true, between: between},
		{kind: "valAx", id: idY, cross: idX, position: yPos, spec: y, grid: true, line: points, between: between},
	}
	if secondary {
		x2, y2 := w.s.SecondaryXAxis, w.s.SecondaryYAxis
		// The second category axis is there to cross the values with; the
		// secondary values stand on the far side.
		if x2 == (AxisSpec{}) {
			x2.Hidden = drawing.Set(true)
		}
		if y2.Crosses == "" {
			if _, ok := y2.CrossesAt.Get(); !ok {
				y2.Crosses = "max"
			}
		}
		out = append(out,
			axisDef{kind: xKind(x2), id: idX2, cross: idY2, position: x2Pos, spec: x2, line: true, between: between},
			axisDef{kind: "valAx", id: idY2, cross: idX2, position: y2Pos, spec: y2, between: between})
	}
	if w.seriesAxis() {
		out = append(out, axisDef{kind: "serAx", id: idSeries, cross: idY, position: "bottom", line: true})
	}
	return out
}

func axisTitleXML(text string) string {
	t := TextFormat{Size: drawing.Set(10.0), Color: muted(65000)}
	return wrap("title", richXML(text)+boolTag("overlay", false)+textXML(t))
}

func gridXML(name string, pct int32) string {
	return wrap(name, spPrXML(&Format{Line: hairline(muted(pct)), HasLine: true}))
}

// scalingXML is the c:scaling of an axis.
func scalingXML(a *AxisSpec) string {
	out := ""
	if v := a.LogBase.Or(0); v != 0 {
		out += floatTag("logBase", v)
	}
	if v, _ := a.Reverse.Get(); v {
		out += tag("orientation", "maxMin")
	} else {
		out += tag("orientation", "minMax")
	}
	if v, ok := a.Max.Get(); ok {
		out += floatTag("max", v)
	}
	if v, ok := a.Min.Get(); ok {
		out += floatTag("min", v)
	}
	return wrap("scaling", out)
}

var positionCodes = map[string]string{"left": "l", "right": "r", "top": "t", "bottom": "b"}

func (w *writer) axisXML(d axisDef) string {
	a := &d.spec
	out := intTag("axId", d.id) + scalingXML(a) + boolTag("delete", is(a.Hidden)) + tag("axPos", positionCodes[or(string(a.Position), d.position)])
	grid := d.grid
	if v, ok := a.MajorGridlines.Get(); ok {
		grid = v
	}
	if grid {
		out += gridXML("majorGridlines", 15000)
	}
	if is(a.MinorGridlines) {
		out += gridXML("minorGridlines", 5000)
	}
	if v := a.Title.Or(""); v != "" {
		out += axisTitleXML(v)
	}
	switch {
	case a.FormatCode.Or("") != "":
		out += `<c:numFmt formatCode="` + escape(a.FormatCode.Value) + `" sourceLinked="0"/>`
	case d.kind != "serAx":
		code := "General"
		if d.kind == "dateAx" {
			code = "m/d/yyyy"
		} else if d.kind == "valAx" && w.s.Grouping == PercentStacked {
			code = "0%"
		}
		out += `<c:numFmt formatCode="` + code + `" sourceLinked="1"/>`
	}
	out += tag("majorTickMark", or(string(a.MajorTickMark), "none")) + tag("minorTickMark", or(string(a.MinorTickMark), "none")) +
		tag("tickLblPos", or(string(a.LabelPosition), "nextTo"))
	switch {
	case a.Format != nil:
		out += spPrXML(a.Format)
	case d.line:
		out += spPrXML(&Format{Line: hairline(muted(25000)), HasLine: true})
	default:
		out += spPrXML(&Format{Fill: drawing.Fill{Kind: drawing.NoFill}, Line: noLine, HasLine: true})
	}
	if a.Text != nil {
		out += textXML(merged(TextFormat{Size: drawing.Set(9.0), Color: muted(65000)}, a.Text))
	}
	out += intTag("crossAx", d.cross)
	if v, ok := a.CrossesAt.Get(); ok {
		out += floatTag("crossesAt", v)
	} else {
		out += tag("crosses", or(string(a.Crosses), "autoZero"))
	}
	units := func() {
		if v, ok := a.MajorUnit.Get(); ok {
			out += floatTag("majorUnit", v)
		}
		if v, ok := a.MinorUnit.Get(); ok {
			out += floatTag("minorUnit", v)
		}
	}
	switch d.kind {
	case "catAx":
		out += boolTag("auto", true) + tag("lblAlgn", "ctr") + intTag("lblOffset", 100)
		if v := a.LabelSkip.Or(0); v > 0 {
			out += intTag("tickLblSkip", v)
		}
		out += boolTag("noMultiLvlLbl", false)
	case "dateAx":
		out += boolTag("auto", true) + intTag("lblOffset", 100) + tag("baseTimeUnit", "days")
		units()
	case "valAx":
		out += tag("crossBetween", d.between)
		units()
	case "serAx":
		if v := a.LabelSkip.Or(0); v > 0 {
			out += intTag("tickLblSkip", v)
		}
	}
	return wrap(d.kind, out)
}

func (w *writer) view3D() string {
	if !w.s.ThreeD && w.types[0] != Surface {
		return ""
	}
	view := func(x, y int, square bool, perspective int) string {
		out := intTag("rotX", x) + intTag("rotY", y) + boolTag("rAngAx", square)
		if perspective >= 0 {
			out += intTag("perspective", perspective)
		}
		return wrap("view3D", out)
	}
	switch {
	case w.types[0] == Pie:
		return view(30, 0, false, -1)
	case w.types[0] == Surface && !w.s.ThreeD:
		return view(90, 0, false, 0)
	case w.types[0] == Surface:
		return view(15, 20, false, 30)
	}
	return view(15, 20, true, -1)
}

// autoTitle reports a chart that shows the name of its one series.
func (w *writer) autoTitle() bool {
	return w.s.Title == "" && w.s.TitleRef == "" && !w.s.NoTitle && len(w.series) == 1 &&
		(w.series[0].Name != "" || w.series[0].NameRef != "")
}

var titleText = TextFormat{Size: drawing.Set(14.0), Bold: drawing.Set(false), Color: muted(65000)}

// titleXML is the c:title of typed text or of a cell, or of the automatic title
// when both are "".
func titleXML(text, ref string) string {
	tx := ""
	switch {
	case ref != "":
		cache := ""
		if text != "" {
			cache = wrap("strCache", intTag("ptCount", 1)+`<c:pt idx="0">`+wrap("v", escape(text))+`</c:pt>`)
		}
		tx = wrap("tx", refXML("strRef", ref, cache))
	case text != "":
		tx = richXML(text)
	}
	return wrap("title", tx+boolTag("overlay", false)+textXML(titleText))
}

func (w *writer) legendXML() string {
	position := w.s.Legend
	if position == LegendAuto {
		if len(w.series) < 2 && !w.vary() && w.types[0] != Surface {
			return ""
		}
		position = LegendBottom
	}
	if position == LegendNone {
		return ""
	}
	return legendElement(position, w.s.LegendOverlay)
}

var legendCodes = map[LegendPosition]string{LegendRight: "r", LegendLeft: "l", LegendTop: "t", LegendBottom: "b", LegendTopRight: "tr"}

func legendElement(position LegendPosition, overlay bool) string {
	return wrap("legend", tag("legendPos", legendCodes[position])+boolTag("overlay", overlay))
}

// part writes the chart part. tail goes before the end of the root element.
func (w *writer) part(tail string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
		`<c:chartSpace xmlns:c="` + nsC + `" xmlns:a="` + nsA + `" xmlns:r="` + nsR + `">` +
		boolTag("date1904", false) + boolTag("roundedCorners", false) + "<c:chart>")
	title := w.s.Title != "" || w.s.TitleRef != ""
	switch {
	case title:
		b.WriteString(titleXML(w.s.Title, w.s.TitleRef) + boolTag("autoTitleDeleted", false))
	case w.autoTitle():
		b.WriteString(titleXML("", "") + boolTag("autoTitleDeleted", false))
	default:
		b.WriteString(boolTag("autoTitleDeleted", true))
	}
	b.WriteString(w.view3D() + "<c:plotArea><c:layout/>")
	for _, g := range w.groups() {
		b.WriteString(w.groupXML(g))
	}
	for _, a := range w.axes() {
		b.WriteString(w.axisXML(a))
	}
	if w.s.DataTable {
		b.WriteString(wrap("dTable", boolTag("showHorzBorder", true)+boolTag("showVertBorder", true)+
			boolTag("showOutline", true)+boolTag("showKeys", true)))
	}
	plot := w.s.Plot
	if plot == nil {
		plot = &Format{Fill: drawing.Fill{Kind: drawing.NoFill}, Line: noLine, HasLine: true}
	}
	b.WriteString(spPrXML(plot) + "</c:plotArea>")
	b.WriteString(w.legendXML())
	b.WriteString(boolTag("plotVisOnly", true) + tag("dispBlanksAs", or(string(w.s.Blanks), "gap")) + "</c:chart>")
	area := w.s.Area
	if area == nil {
		area = &Format{Fill: drawing.Solid(drawing.ThemeColorRef("bg1")), Line: hairline(muted(15000)), HasLine: true}
	}
	text := merged(TextFormat{Size: drawing.Set(9.0), Color: muted(65000), Font: "+mn-lt"}, w.s.Text)
	b.WriteString(spPrXML(area) + textXML(text) + tail + "</c:chartSpace>")
	if w.strict {
		return []byte(strictXML(b.String()))
	}
	return []byte(b.String())
}

// The percentages of the chart schema that Strict documents write with a "%"
// (ECMA-376 Part 1, 22.9.2.9).
var percentElements = regexp.MustCompile(`<c:(gapWidth|gapDepth|overlap|holeSize|bubbleScale|secondPieSize|lblOffset) val="(-?[0-9]+)"`)

var strictNames = strings.NewReplacer(
	`="`+nsC+`"`, `="http://purl.oclc.org/ooxml/drawingml/chart"`,
	`="`+nsA+`"`, `="http://purl.oclc.org/ooxml/drawingml/main"`,
	`="`+nsR+`"`, `="http://purl.oclc.org/ooxml/officeDocument/relationships"`)

// strictXML writes chart markup the way Strict documents have it. Text is
// escaped where it is written, so only markup matches.
func strictXML(s string) string {
	s = percentElements.ReplaceAllString(drawing.StrictPercentages(s), `<c:$1 val="$2%"`)
	return strictNames.Replace(s)
}
