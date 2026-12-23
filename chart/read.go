package chart

import (
	"iter"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

const (
	nsC  = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsA  = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsCX = "http://schemas.microsoft.com/office/drawing/2014/chartex"
	nsMC = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsR  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
)

// What one chart may hold. A part beyond these fails with diag.ErrLimit.
const (
	maxPoints = 1 << 21 // cached points over the whole chart
	maxSeries = 4096
	maxGroups = 64
	maxAxes   = 32
	maxLevels = 8
	maxParts  = 10000 // trendlines, error bars, labels and point overrides
)

// Option changes how a chart is read, edited or written: [WithLimits] how a
// part is parsed, [WithWorkbook] where an editor writes data, [AsStrict] what
// [Marshal] writes. Each says which functions use it; the others ignore it.
type Option interface{ apply(*config) }

type config struct {
	lim      diag.Limits
	part     string
	strict   bool
	resolve  func(v *Values, text bool) error
	workbook []byte
}

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the limits on the size of the parsed XML. [Read], [Edit],
// [Find] and [Chart.SetStyleParts] use it; [Marshal] parses nothing.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// AsStrict makes [Marshal] write the part for a Strict package. Only the
// functions that write new charts use it; the others keep the class of the part
// they are given.
func AsStrict() Option { return option(func(c *config) { c.strict = true }) }

// Read parses a chart part: a c:chartSpace or a cx:chartSpace. The data is
// retained. It fails with [diag.ErrFormat] for XML that is not well formed and
// for any other root element, and with [diag.ErrLimit] for a chart beyond the
// limits. It uses the option [WithLimits].
func Read(data []byte, opts ...Option) (*Chart, error) {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	doc, err := markup.Parse(data, markup.WithLimits(cfg.lim), markup.WithPart(cfg.part))
	if err != nil {
		return nil, err
	}
	root := doc.Root()
	r := &reader{c: &Chart{Blanks: BlanksGap, doc: doc}, part: cfg.part}
	switch {
	case root.Is(nsC, "chartSpace"):
		r.classic(root)
	case root.Is(nsCX, "chartSpace"):
		r.c.Extended = true
		r.extended(root)
	default:
		return nil, diag.NewError(diag.ErrFormat, "chart.not-a-chart", diag.Location{Part: cfg.part}, "the root element is not a chart space")
	}
	if r.err != nil {
		return nil, r.err
	}
	return r.c, nil
}

// Bytes returns the part, with the caches that [Chart.Refresh] replaced
// written into it. It is nil for a Chart that was not read.
func (c *Chart) Bytes() []byte {
	if c.doc == nil {
		return nil
	}
	return c.doc.Bytes()
}

type reader struct {
	c                      *Chart
	part                   string
	points, series, extras int
	err                    error
}

func (r *reader) exceed(what string) {
	if r.err == nil {
		r.err = diag.NewError(diag.ErrLimit, "chart.limit", diag.Location{Part: r.part}, "too many "+what)
	}
}

func (r *reader) extra() bool {
	r.extras++
	if r.extras > maxParts {
		r.exceed("chart items")
		return false
	}
	return true
}

// children yields the element children of n. Markup compatibility blocks are
// seen through: the fallback, which every consumer understands, is taken, else
// the first choice (ECMA-376 Part 3, 9).
func children(n markup.Node) iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) { walkChildren(n, 0, yield) }
}

func walkChildren(n markup.Node, depth int, yield func(markup.Node) bool) bool {
	for e := range n.Elements() {
		if !e.Is(nsMC, "AlternateContent") {
			if !yield(e) {
				return false
			}
			continue
		}
		pick := e.Child(nsMC, "Fallback")
		if pick.IsZero() {
			pick = e.Child(nsMC, "Choice")
		}
		if depth < 4 && !walkChildren(pick, depth+1, yield) {
			return false
		}
	}
	return true
}

func find(n markup.Node, ns, local string) markup.Node {
	for e := range children(n) {
		if e.Is(ns, local) {
			return e
		}
	}
	return markup.Node{}
}

func cc(n markup.Node, local string) markup.Node { return find(n, nsC, local) }
func ac(n markup.Node, local string) markup.Node { return find(n, nsA, local) }

func attr(n markup.Node, name string) string {
	if n.IsZero() {
		return ""
	}
	v, _ := n.Attr("", name)
	return v
}

// val is the val attribute of a chart child.
func val(n markup.Node, local string) string { return attr(cc(n, local), "val") }

// flag reads a CT_Boolean child: absent is def, and an element without val is
// true.
func flag(n markup.Node, local string, def bool) bool {
	e := cc(n, local)
	if e.IsZero() {
		return def
	}
	switch attr(e, "val") {
	case "0", "false", "off":
		return false
	}
	return true
}

func number(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func optFloat(n markup.Node, local string) drawing.Opt[float64] {
	if v, ok := number(val(n, local)); ok {
		return drawing.Set(v)
	}
	return drawing.Opt[float64]{}
}

// integer reads a chart child's val, kept within the bounds its type gives.
func integer(n markup.Node, local string, def, lo, hi int) int {
	v, ok := number(strings.TrimSuffix(val(n, local), "%"))
	if !ok {
		return def
	}
	return int(max(float64(lo), min(float64(hi), v)))
}

func optInt(n markup.Node, local string, lo, hi int) drawing.Opt[int] {
	if _, ok := number(val(n, local)); !ok {
		return drawing.Opt[int]{}
	}
	return drawing.Set(integer(n, local, 0, lo, hi))
}

func str(n markup.Node, local, def string) string {
	if v := val(n, local); v != "" {
		return v
	}
	return def
}

func text(n markup.Node) string {
	if n.IsZero() {
		return ""
	}
	return n.Text()
}

// ---- formatting ----

func formatOf(spPr markup.Node) *Format {
	if spPr.IsZero() {
		return nil
	}
	f := &Format{}
	for e := range children(spPr) {
		if e.Is(nsA, "ln") {
			f.Line, f.HasLine = drawing.ParseLine(e), true
		} else if f.Fill.Kind == drawing.FillUnset && e.Name().Space == nsA {
			f.Fill = drawing.ParseFill(e)
		}
	}
	return f
}

func spPr(n markup.Node) *Format { return formatOf(cc(n, "spPr")) }

// runProperties merges the character properties of a:rPr or a:defRPr into f.
func runProperties(f *TextFormat, p markup.Node) {
	if p.IsZero() {
		return
	}
	if v, ok := number(attr(p, "sz")); ok && v > 0 && v <= 400000 {
		f.Size = drawing.Set(v / 100)
	}
	for _, b := range []struct {
		name string
		to   *drawing.Opt[bool]
	}{{"b", &f.Bold}, {"i", &f.Italic}} {
		if v := attr(p, b.name); v != "" {
			*b.to = drawing.Set(v == "1" || v == "true")
		}
	}
	for e := range children(p) {
		switch {
		case e.Is(nsA, "solidFill"):
			if c := drawing.ParseFill(e).Color; c.IsSet() {
				f.Color = c
			}
		case e.Is(nsA, "latin"):
			if t := attr(e, "typeface"); t != "" {
				f.Font = t
			}
		}
	}
}

// textProperties reads a txPr element: the body's rotation and the default run
// properties of its first paragraph.
func textProperties(txPr markup.Node) *TextFormat {
	if txPr.IsZero() {
		return nil
	}
	f := &TextFormat{}
	// -60000000 is the value Office writes for "not rotated".
	if v, ok := number(attr(ac(txPr, "bodyPr"), "rot")); ok && v >= -5400000 && v <= 5400000 {
		f.Rotation = drawing.Set(drawing.Angle(v))
	}
	runProperties(f, ac(ac(ac(txPr, "p"), "pPr"), "defRPr"))
	return f
}

func txPr(n markup.Node) *TextFormat { return textProperties(cc(n, "txPr")) }

// richText reads rich text: its paragraphs joined by line feeds, and the
// formatting of the first run merged into f.
func richText(rich markup.Node, f *TextFormat) string {
	var b strings.Builder
	first, para := true, 0
	for p := range children(rich) {
		if !p.Is(nsA, "p") {
			continue
		}
		if para > 0 {
			b.WriteByte('\n')
		}
		if para++; para > 1000 {
			break
		}
		for e := range children(p) {
			switch {
			case e.Is(nsA, "pPr") && para == 1:
				runProperties(f, ac(e, "defRPr"))
			case e.Is(nsA, "r"), e.Is(nsA, "fld"):
				if first {
					runProperties(f, ac(e, "rPr"))
					first = false
				}
				b.WriteString(text(ac(e, "t")))
			case e.Is(nsA, "br"):
				b.WriteByte('\n')
			}
		}
	}
	if v, ok := number(attr(ac(rich, "bodyPr"), "rot")); ok && v >= -5400000 && v <= 5400000 {
		f.Rotation = drawing.Set(drawing.Angle(v))
	}
	return b.String()
}

// ---- classic charts ----

func (r *reader) classic(root markup.Node) {
	c := r.c
	c.Style = integer(root, "style", 0, 0, 48)
	if m := cc(root, "clrMapOvr"); !m.IsZero() {
		cm := drawing.ParseColorMap(m)
		c.ColorMap = &cm
	}
	c.AreaFormat, c.Text = spPr(root), txPr(root)
	c.Date1904 = flag(root, "date1904", false)
	chart := cc(root, "chart")
	c.AutoTitleDeleted = flag(chart, "autoTitleDeleted", false)
	if t := cc(chart, "title"); !t.IsZero() {
		c.Title = r.title(t)
	}
	if e := cc(chart, "dispBlanksAs"); !e.IsZero() {
		switch attr(e, "val") {
		case "gap":
			c.Blanks = BlanksGap
		case "span":
			c.Blanks = BlanksSpan
		default:
			c.Blanks = BlanksZero
		}
	}
	if l := cc(chart, "legend"); !l.IsZero() {
		c.Legend = r.legend(l)
	}
	plot := cc(chart, "plotArea")
	c.PlotLayout = manualLayout(cc(plot, "layout"))
	c.PlotFormat = spPr(plot)
	if t := cc(plot, "dTable"); !t.IsZero() {
		c.DataTable = true
		c.Table = &DataTable{HorizontalBorder: flag(t, "showHorzBorder", false), VerticalBorder: flag(t, "showVertBorder", false),
			Outline: flag(t, "showOutline", false), Keys: flag(t, "showKeys", false), Format: spPr(t), Text: txPr(t)}
	}
	for e := range children(plot) {
		if e.Name().Space != nsC {
			continue
		}
		switch name := e.LocalName(); {
		case name == "catAx" || name == "valAx" || name == "dateAx" || name == "serAx":
			if len(c.Axes) >= maxAxes {
				r.exceed("axes")
				return
			}
			c.Axes = append(c.Axes, r.axis(e, name))
		case strings.HasSuffix(name, "Chart"):
			if len(c.Groups) >= maxGroups {
				r.exceed("chart groups")
				return
			}
			c.Groups = append(c.Groups, r.group(e, name))
		}
	}
	c.markSecondary()
}

// markSecondary marks the groups that use other axes than the first group
// with axes.
func (c *Chart) markSecondary() {
	var first []int
	for _, g := range c.Groups {
		if len(g.AxisIDs) == 0 {
			continue
		}
		if first == nil {
			first = g.AxisIDs
			continue
		}
		g.Secondary = !slices.ContainsFunc(g.AxisIDs, func(id int) bool { return slices.Contains(first, id) })
	}
}

var groupTypes = map[string]Type{
	"barChart": Column, "bar3DChart": Column, "lineChart": Line, "line3DChart": Line,
	"areaChart": Area, "area3DChart": Area, "pieChart": Pie, "pie3DChart": Pie,
	"doughnutChart": Doughnut, "ofPieChart": OfPie, "scatterChart": Scatter, "bubbleChart": Bubble,
	"radarChart": Radar, "stockChart": Stock, "surfaceChart": Surface, "surface3DChart": Surface,
}

func (r *reader) group(n markup.Node, name string) *Group {
	g := &Group{Type: groupTypes[name], Grouping: Standard, GapWidth: 150, HoleSize: 10, BubbleScale: 100, SecondSize: 75}
	if g.Type == "" {
		g.Type = Unknown
	}
	g.ThreeD = strings.Contains(name, "3D")
	if g.Type == Column && val(n, "barDir") != "col" && !cc(n, "barDir").IsZero() {
		// barDir defaults to col (CT_BarDir).
		if v := val(n, "barDir"); v != "" {
			g.Type = Bar
		}
	}
	switch val(n, "grouping") {
	case "stacked":
		g.Grouping = Stacked
	case "percentStacked":
		g.Grouping = PercentStacked
	}
	g.VaryColors = flag(n, "varyColors", false)
	g.GapWidth = integer(n, "gapWidth", g.GapWidth, 0, 500)
	g.Overlap = integer(n, "overlap", 0, -100, 100)
	g.FirstSliceAngle = integer(n, "firstSliceAng", 0, 0, 360)
	g.HoleSize = integer(n, "holeSize", g.HoleSize, 1, 90)
	g.BubbleScale = integer(n, "bubbleScale", 100, 0, 300)
	g.Style = ChartStyle(val(n, "scatterStyle") + val(n, "radarStyle"))
	if u := cc(n, "upDownBars"); !u.IsZero() {
		g.UpDownBars = true
		g.GapWidth = integer(u, "gapWidth", g.GapWidth, 0, 500)
		g.UpBars, g.DownBars = spPr(cc(u, "upBars")), spPr(cc(u, "downBars"))
	}
	if h := cc(n, "hiLowLines"); !h.IsZero() {
		g.HighLowLines, g.LineFormat = true, spPr(h)
	}
	if d := cc(n, "dropLines"); !d.IsZero() {
		g.DropLines = true
		if g.LineFormat == nil {
			g.LineFormat = spPr(d)
		}
	}
	g.SeriesLines = !cc(n, "serLines").IsZero()
	g.Markers = g.Type == Line && flag(n, "marker", false)
	g.Wireframe = flag(n, "wireframe", false)
	g.SizeByWidth = val(n, "sizeRepresents") == "w"
	for e := range children(cc(n, "bandFmts")) {
		if e.Is(nsC, "bandFmt") && r.extra() {
			g.Bands = append(g.Bands, &DataPoint{Index: integer(e, "idx", 0, 0, maxPoints), Format: spPr(e)})
		}
	}
	if g.Type == OfPie {
		g.BarOfPie = val(n, "ofPieType") == "bar"
		g.SplitType = str(n, "splitType", "auto")
		g.SplitPos, _ = number(val(n, "splitPos"))
		g.SecondSize = integer(n, "secondPieSize", 75, 5, 200)
		for e := range children(cc(n, "custSplit")) {
			if v, ok := number(attr(e, "val")); ok && r.extra() && v >= 0 && v < maxPoints {
				g.CustomSplit = append(g.CustomSplit, int(v))
			}
		}
	}
	for e := range children(n) {
		switch {
		case e.Is(nsC, "axId"):
			if v, err := strconv.ParseInt(attr(e, "val"), 10, 64); err == nil && len(g.AxisIDs) < 3 {
				g.AxisIDs = append(g.AxisIDs, int(v))
			}
		case e.Is(nsC, "ser"):
			if r.series++; r.series > maxSeries {
				r.exceed("series")
				return g
			}
			g.Series = append(g.Series, r.ser(e, g))
		case e.Is(nsC, "dLbls"):
			g.Labels = r.labels(e)
		}
	}
	return g
}

func (r *reader) ser(n markup.Node, g *Group) *Series {
	s := &Series{Index: integer(n, "idx", 0, 0, 1<<30), Order: integer(n, "order", 0, 0, 1<<30), Format: spPr(n)}
	if tx := cc(n, "tx"); !tx.IsZero() {
		if ref := cc(tx, "strRef"); !ref.IsZero() {
			s.NameRef = text(cc(ref, "f"))
			cache := cc(ref, "strCache")
			var parts []string
			for pt := range children(cache) {
				if pt.Is(nsC, "pt") {
					parts = append(parts, text(cc(pt, "v")))
				}
			}
			s.Name, s.HasName = strings.Join(parts, " "), !cache.IsZero()
			r.c.refs = append(r.c.refs, &cacheRef{series: s, node: ref, ref: s.NameRef})
		} else if v := cc(tx, "v"); !v.IsZero() {
			s.Name, s.HasName = text(v), true
		}
	}
	s.Categories = r.data(cc(n, "cat"))
	if g.Type == Scatter || g.Type == Bubble {
		s.XValues = r.data(cc(n, "xVal"))
		s.Values = r.data(cc(n, "yVal"))
		s.BubbleSizes = r.data(cc(n, "bubbleSize"))
	} else {
		s.Values = r.data(cc(n, "val"))
	}
	if m := cc(n, "marker"); !m.IsZero() {
		s.Marker = marker(m)
	}
	s.Smooth = flag(n, "smooth", false)
	s.Explosion = integer(n, "explosion", 0, 0, 400)
	s.InvertIfNegative = flag(n, "invertIfNegative", false)
	for e := range children(n) {
		switch {
		case e.Is(nsC, "dPt"):
			if !r.extra() {
				return s
			}
			p := &DataPoint{Index: integer(e, "idx", 0, 0, maxPoints), Explosion: optInt(e, "explosion", 0, 400),
				Format: spPr(e), InvertIfNegative: flag(e, "invertIfNegative", false)}
			if m := cc(e, "marker"); !m.IsZero() {
				p.Marker = marker(m)
			}
			s.Points = append(s.Points, p)
		case e.Is(nsC, "dLbls"):
			s.Labels = r.labels(e)
		case e.Is(nsC, "trendline"):
			if !r.extra() {
				return s
			}
			t := &Trendline{Type: str(e, "trendlineType", "linear"), Name: text(cc(e, "name")),
				Order: integer(e, "order", 2, 2, 6), Period: integer(e, "period", 2, 2, 255),
				Intercept: optFloat(e, "intercept"), Format: spPr(e),
				ShowEquation: flag(e, "dispEq", false), ShowRSquared: flag(e, "dispRSqr", false)}
			t.Forward, _ = number(val(e, "forward"))
			t.Backward, _ = number(val(e, "backward"))
			s.Trendlines = append(s.Trendlines, t)
		case e.Is(nsC, "errBars"):
			if !r.extra() {
				return s
			}
			b := &ErrorBars{Direction: str(e, "errDir", "y"), BarType: str(e, "errBarType", "both"),
				ValueType: str(e, "errValType", "fixedVal"), EndCap: !flag(e, "noEndCap", false), Format: spPr(e)}
			b.Value, _ = number(val(e, "val"))
			if d := r.data(cc(e, "plus")); d != nil {
				b.Plus = d.Numbers
			}
			if d := r.data(cc(e, "minus")); d != nil {
				b.Minus = d.Numbers
			}
			s.ErrorBars = append(s.ErrorBars, b)
		}
	}
	return s
}

func marker(m markup.Node) *Marker {
	return &Marker{Symbol: val(m, "symbol"), Size: integer(m, "size", 5, 2, 72), Format: spPr(m)}
}

// data reads a cat, val, xVal, yVal, bubbleSize, plus or minus element.
func (r *reader) data(n markup.Node) *Data {
	if n.IsZero() {
		return nil
	}
	d := &Data{}
	var cache, ref markup.Node
	for e := range children(n) {
		if e.Name().Space != nsC {
			continue
		}
		switch e.LocalName() {
		case "numRef":
			d.Numeric, ref, cache = true, e, cc(e, "numCache")
		case "strRef":
			ref, cache = e, cc(e, "strCache")
		case "multiLvlStrRef":
			ref, cache = e, cc(e, "multiLvlStrCache")
		case "numLit":
			d.Numeric, cache = true, e
		case "strLit":
			cache = e
		}
	}
	if !ref.IsZero() {
		d.Ref = text(cc(ref, "f"))
		if d.Ref != "" {
			r.c.refs = append(r.c.refs, &cacheRef{data: d, node: ref, ref: d.Ref})
		}
	} else if cache.IsZero() {
		return nil
	}
	d.FormatCode = text(cc(cache, "formatCode"))
	count := integer(cache, "ptCount", -1, 0, math.MaxInt32)
	if lvls := levelsOf(cache); len(lvls) > 0 {
		for i, lvl := range lvls {
			list := r.strings(lvl, count, "pt")
			if i == 0 {
				d.Texts = list
			} else {
				d.Levels = append(d.Levels, list)
			}
		}
		return d
	}
	list := r.strings(cache, count, "pt")
	if !d.Numeric {
		d.Texts = list
		return d
	}
	d.Numbers = make([]float64, len(list))
	for i, s := range list {
		v, ok := number(s)
		if !ok {
			v = math.NaN()
		}
		d.Numbers[i] = v
	}
	return d
}

func levelsOf(cache markup.Node) []markup.Node {
	var out []markup.Node
	for e := range children(cache) {
		if e.Is(nsC, "lvl") && len(out) < maxLevels {
			out = append(out, e)
		}
	}
	return out
}

// strings lays the points of a cache out by their idx. count is ptCount, or -1
// when the cache states none.
func (r *reader) strings(cache markup.Node, count int, point string) []string {
	if count > maxPoints-r.points {
		r.exceed("data points")
		return nil
	}
	list := make([]string, max(count, 0))
	next := 0
	for pt := range children(cache) {
		if pt.LocalName() != point {
			continue
		}
		i := next
		if s := attr(pt, "idx"); s != "" {
			v, err := strconv.Atoi(s)
			if err != nil || v < 0 {
				continue
			}
			i = v
		}
		next = i + 1
		if i >= len(list) {
			// Points beyond ptCount are kept only when there is no count.
			if count >= 0 {
				continue
			}
			if i >= maxPoints-r.points {
				r.exceed("data points")
				return nil
			}
			list = append(list, make([]string, i+1-len(list))...)
		}
		if pt.Is(nsCX, "pt") {
			list[i] = pt.Text()
		} else {
			list[i] = text(cc(pt, "v"))
		}
	}
	r.points += len(list)
	return list
}

func (r *reader) labels(n markup.Node) *Labels {
	l := &Labels{}
	l.read(n)
	for e := range children(n) {
		if !e.Is(nsC, "dLbl") || !r.extra() {
			continue
		}
		p := &PointLabel{Index: integer(e, "idx", 0, 0, maxPoints), Layout: manualLayout(cc(e, "layout"))}
		p.Labels.read(e)
		if rich := cc(cc(e, "tx"), "rich"); !rich.IsZero() {
			f := TextFormat{}
			p.Rich = richText(rich, &f)
		}
		l.Points = append(l.Points, p)
	}
	return l
}

func (l *Labels) read(n markup.Node) {
	l.Deleted = flag(n, "delete", false)
	l.Value = flag(n, "showVal", false)
	l.Category = flag(n, "showCatName", false)
	l.SeriesName = flag(n, "showSerName", false)
	l.Percent = flag(n, "showPercent", false)
	l.LegendKey = flag(n, "showLegendKey", false)
	l.BubbleSize = flag(n, "showBubbleSize", false)
	l.Position = val(n, "dLblPos")
	l.FormatCode = attr(cc(n, "numFmt"), "formatCode")
	l.Separator = text(cc(n, "separator"))
	l.Format, l.Text = spPr(n), txPr(n)
}

func manualLayout(layout markup.Node) *ManualLayout {
	m := cc(layout, "manualLayout")
	if m.IsZero() {
		return nil
	}
	// A mode or target element without val, or none, takes the defaults of
	// CT_LayoutMode (factor) and CT_LayoutTarget (outer).
	return &ManualLayout{
		Inner:   val(m, "layoutTarget") == "inner",
		XFactor: val(m, "xMode") != "edge", YFactor: val(m, "yMode") != "edge",
		WidthIsRight: val(m, "wMode") == "edge", HeightIsBottom: val(m, "hMode") == "edge",
		X: optFloat(m, "x"), Y: optFloat(m, "y"), Width: optFloat(m, "w"), Height: optFloat(m, "h"),
	}
}

func (r *reader) title(t markup.Node) *Title {
	out := &Title{Overlay: flag(t, "overlay", false), Layout: manualLayout(cc(t, "layout")), Format: spPr(t)}
	font := txPr(t)
	if tx := cc(t, "tx"); !tx.IsZero() {
		if rich := cc(tx, "rich"); !rich.IsZero() {
			if font == nil {
				font = &TextFormat{}
			}
			out.Text = richText(rich, font)
		} else if ref := cc(tx, "strRef"); !ref.IsZero() {
			out.Ref = text(cc(ref, "f"))
			var parts []string
			for pt := range children(cc(ref, "strCache")) {
				if pt.Is(nsC, "pt") {
					parts = append(parts, text(cc(pt, "v")))
				}
			}
			out.Text = strings.Join(parts, " ")
			r.c.refs = append(r.c.refs, &cacheRef{title: out, node: ref, ref: out.Ref})
		}
	}
	out.Font = font
	return out
}

var legendPositions = map[string]LegendPosition{"r": LegendRight, "l": LegendLeft, "t": LegendTop, "b": LegendBottom, "tr": LegendTopRight}

func (r *reader) legend(n markup.Node) *Legend {
	l := &Legend{Position: LegendRight, Overlay: flag(n, "overlay", false), Layout: manualLayout(cc(n, "layout")),
		Format: spPr(n), Text: txPr(n)}
	if p, ok := legendPositions[val(n, "legendPos")]; ok {
		l.Position = p
	}
	for e := range children(n) {
		if e.Is(nsC, "legendEntry") && flag(e, "delete", false) && r.extra() {
			l.DeletedEntries = append(l.DeletedEntries, integer(e, "idx", 0, 0, maxPoints))
		}
	}
	slices.Sort(l.DeletedEntries)
	return l
}

var axisKinds = map[string]string{"catAx": "category", "valAx": "value", "dateAx": "date", "serAx": "series"}

var axisPositions = map[string]AxisPosition{"b": AxisBottom, "l": AxisLeft, "t": AxisTop, "r": AxisRight}

func (r *reader) axis(n markup.Node, name string) *Axis {
	a := &Axis{
		ID:          integer(n, "axId", 0, math.MinInt32, math.MaxUint32),
		Kind:        axisKinds[name],
		Position:    axisPositions[val(n, "axPos")],
		CrossAxisID: integer(n, "crossAx", 0, math.MinInt32, math.MaxUint32),
		Crosses:     Crossing(str(n, "crosses", "autoZero")),
		CrossesAt:   optFloat(n, "crossesAt"),
		Hidden:      flag(n, "delete", false),
		// CT_TickMark defaults to cross and CT_TickLblPos to nextTo.
		MajorTickMark: TickMark(str(n, "majorTickMark", "cross")),
		MinorTickMark: TickMark(str(n, "minorTickMark", "cross")),
		LabelPosition: TickLabelPosition(str(n, "tickLblPos", "nextTo")),
		CrossBetween:  str(n, "crossBetween", "between"),
		MajorUnit:     optFloat(n, "majorUnit"),
		MinorUnit:     optFloat(n, "minorUnit"),
		TickLabelSkip: optInt(n, "tickLblSkip", 1, maxPoints),
		TickMarkSkip:  optInt(n, "tickMarkSkip", 1, maxPoints),
		FormatCode:    attr(cc(n, "numFmt"), "formatCode"),
		Format:        spPr(n),
		Text:          txPr(n),
		BaseTimeUnit:  val(n, "baseTimeUnit"),
		MajorTimeUnit: val(n, "majorTimeUnit"),
		MinorTimeUnit: val(n, "minorTimeUnit"),
		LabelOffset:   integer(n, "lblOffset", 100, 0, 1000),
	}
	// CT_TimeUnit's val defaults to days.
	if !cc(n, "baseTimeUnit").IsZero() && a.BaseTimeUnit == "" {
		a.BaseTimeUnit = "days"
	}
	if a.Position == "" {
		a.Position = "bottom"
	}
	if v := attr(cc(n, "numFmt"), "sourceLinked"); v == "1" || v == "true" {
		a.SourceLinked = true
	}
	scaling := cc(n, "scaling")
	a.Reverse = val(scaling, "orientation") == "maxMin"
	a.Min, a.Max = optFloat(scaling, "min"), optFloat(scaling, "max")
	if v := optFloat(scaling, "logBase"); v.Set && v.Value >= 2 && v.Value <= 1000 {
		a.LogBase = v
	}
	if g := cc(n, "majorGridlines"); !g.IsZero() {
		a.MajorGridlines, a.GridlineFormat = true, spPr(g)
	}
	if g := cc(n, "minorGridlines"); !g.IsZero() {
		a.MinorGridlines, a.MinorGridlineFormat = true, spPr(g)
	}
	if u := cc(n, "dispUnits"); !u.IsZero() {
		a.DisplayUnit = val(u, "builtInUnit")
		if a.DisplayUnit == "" {
			a.DisplayUnit = val(u, "custUnit")
		}
	}
	if t := cc(n, "title"); !t.IsZero() {
		a.Title = r.title(t)
	}
	return a
}
