package chart

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// Extended charts, MS-ODRAWXML 2.24.

func xc(n markup.Node, local string) markup.Node { return find(n, nsCX, local) }

func xFormat(n markup.Node) *Format { return formatOf(xc(n, "spPr")) }

func xText(n markup.Node) *TextFormat { return textProperties(xc(n, "txPr")) }

type xData struct {
	strings, values, size *xDim
}

type xDim struct {
	data *Data
	node markup.Node
}

var layoutTypes = map[string]Type{
	"waterfall": Waterfall, "sunburst": Sunburst, "treemap": Treemap, "clusteredColumn": Histogram,
	"boxWhisker": BoxWhisker, "funnel": Funnel, "regionMap": RegionMap,
}

func (r *reader) extended(root markup.Node) {
	c := r.c
	c.AreaFormat, c.Text = xFormat(root), xText(root)
	data := map[string]xData{}
	for d := range children(xc(root, "chartData")) {
		if !d.Is(nsCX, "data") {
			continue
		}
		if len(data) >= maxSeries {
			r.exceed("data blocks")
			return
		}
		var x xData
		for dim := range children(d) {
			switch {
			case dim.Is(nsCX, "strDim") && x.strings == nil:
				x.strings = r.dimension(dim, false)
			case dim.Is(nsCX, "numDim") && attr(dim, "type") == "size" && x.size == nil:
				x.size = r.dimension(dim, true)
			case dim.Is(nsCX, "numDim") && x.values == nil:
				x.values = r.dimension(dim, true)
			}
		}
		data[attr(d, "id")] = x
	}
	chart := xc(root, "chart")
	if t := xc(chart, "title"); !t.IsZero() {
		c.Title = r.extendedTitle(t)
	}
	if l := xc(chart, "legend"); !l.IsZero() {
		c.Legend = &Legend{Position: LegendRight, Overlay: truth(attr(l, "overlay")), Format: xFormat(l), Text: xText(l)}
		if p, ok := legendPositions[attr(l, "pos")]; ok {
			c.Legend.Position = p
		}
	}
	plot := xc(chart, "plotArea")
	c.PlotFormat = xFormat(xc(plot, "plotAreaRegion"))
	if c.PlotFormat == nil {
		c.PlotFormat = xFormat(plot)
	}
	gap := -1
	for e := range children(plot) {
		if !e.Is(nsCX, "axis") {
			continue
		}
		if len(c.Axes) >= maxAxes {
			r.exceed("axes")
			return
		}
		c.Axes = append(c.Axes, r.extendedAxis(e))
		if v, ok := number(attr(xc(e, "catScaling"), "gapWidth")); ok {
			gap = int(float64(max(0, min(5, v))*100) + 0.5)
		}
	}
	var all []markup.Node
	for e := range children(xc(plot, "plotAreaRegion")) {
		if e.Is(nsCX, "series") {
			if r.series++; r.series > maxSeries {
				r.exceed("series")
				return
			}
			all = append(all, e)
		}
	}
	for i, e := range all {
		id := attr(e, "layoutId")
		if id == "paretoLine" {
			continue
		}
		typ, ok := layoutTypes[id]
		if !ok {
			typ = Unknown
		}
		pr := xc(e, "layoutPr")
		var pareto markup.Node
		if typ == Histogram {
			for _, o := range all {
				if attr(o, "layoutId") == "paretoLine" && attr(o, "ownerIdx") == strconv.Itoa(i) {
					pareto, typ = o, Pareto
					break
				}
			}
		}
		var g *Group
		for _, have := range c.Groups {
			if have.Type == typ {
				g = have
			}
		}
		if g == nil {
			if len(c.Groups) >= maxGroups {
				r.exceed("chart groups")
				return
			}
			g = &Group{Type: typ, Grouping: Standard, GapWidth: 50, BubbleScale: 100}
			if gap >= 0 {
				g.GapWidth = gap
			}
			c.Groups = append(c.Groups, g)
		}
		if !pareto.IsZero() {
			g.ParetoFormat = xFormat(pareto)
		}
		r.layoutProperties(g, pr)
		s := r.extendedSeries(e, data, len(g.Series))
		s.Index, s.Order = i, i
		for sub := range children(xc(pr, "subtotals")) {
			v, err := strconv.Atoi(attr(sub, "val"))
			if sub.LocalName() == "idx" {
				if t := strings.TrimSpace(sub.Text()); t != "" {
					v, err = strconv.Atoi(t)
				}
			}
			if err != nil || v < 0 || !r.extra() {
				continue
			}
			s.point(v).Subtotal = true
		}
		slices.SortStableFunc(s.Points, func(a, b *DataPoint) int { return a.Index - b.Index })
		g.Series = append(g.Series, s)
	}
}

// point returns the override of a point, adding one when there is none.
func (s *Series) point(i int) *DataPoint {
	for _, p := range s.Points {
		if p.Index == i {
			return p
		}
	}
	p := &DataPoint{Index: i}
	s.Points = append(s.Points, p)
	return p
}

func truth(s string) bool { return s == "1" || s == "true" }

// setting is a value written as a val attribute or as the element's content.
func setting(n markup.Node) (float64, bool) {
	if n.IsZero() {
		return 0, false
	}
	if v := attr(n, "val"); v != "" {
		return number(v)
	}
	return number(n.Text())
}

func (r *reader) layoutProperties(g *Group, pr markup.Node) {
	if v := xc(pr, "visibility"); !v.IsZero() {
		g.MeanLine = g.MeanLine || truth(attr(v, "meanLine"))
		g.MeanMarker = g.MeanMarker || truth(attr(v, "meanMarker"))
		g.Outliers = g.Outliers || truth(attr(v, "outliers"))
		g.InnerPoints = g.InnerPoints || truth(attr(v, "nonoutliers"))
		g.ConnectorLines = g.ConnectorLines || truth(attr(v, "connectorLines"))
	} else if g.Type == Waterfall {
		g.ConnectorLines = true
	}
	if s := xc(pr, "statistics"); !s.IsZero() {
		g.ExclusiveQuartiles = attr(s, "quartileMethod") == "exclusive"
	}
	b := xc(pr, "binning")
	if b.IsZero() {
		return
	}
	g.IntervalClosedLeft = attr(b, "intervalClosed") == "l"
	if v, ok := setting(xc(b, "binSize")); ok && v > 0 {
		g.BinSize = v
	}
	if v, ok := setting(xc(b, "binCount")); ok && v >= 1 {
		g.BinCount = int(min(v, 10000))
	}
	if v, ok := number(attr(b, "underflow")); ok {
		g.Underflow = drawing.Set(v)
	}
	if v, ok := number(attr(b, "overflow")); ok {
		g.Overflow = drawing.Set(v)
	}
}

func (r *reader) dimension(n markup.Node, numeric bool) *xDim {
	d := &Data{Numeric: numeric, Ref: text(xc(n, "f"))}
	var lvls []markup.Node
	for e := range children(n) {
		if e.Is(nsCX, "lvl") && len(lvls) < maxLevels {
			lvls = append(lvls, e)
		}
	}
	for i, lvl := range lvls {
		count := -1
		if v, err := strconv.Atoi(attr(lvl, "ptCount")); err == nil && v >= 0 {
			count = v
		}
		list := r.strings(lvl, count, "pt")
		switch {
		case i > 0:
			if !numeric {
				d.Levels = append(d.Levels, list)
			}
		case numeric:
			d.FormatCode = attr(lvl, "formatCode")
			d.Numbers = make([]float64, len(list))
			for j, s := range list {
				v, ok := number(s)
				if !ok {
					v = math.NaN()
				}
				d.Numbers[j] = v
			}
		default:
			d.Texts = list
		}
	}
	return &xDim{d, n}
}

func (r *reader) extendedSeries(n markup.Node, data map[string]xData, position int) *Series {
	s := &Series{Format: xFormat(n)}
	if tx := xc(xc(n, "tx"), "txData"); !tx.IsZero() {
		s.NameRef = text(xc(tx, "f"))
		if v := xc(tx, "v"); !v.IsZero() {
			s.Name, s.HasName = text(v), true
		}
		if s.NameRef != "" {
			r.c.refs = append(r.c.refs, &cacheRef{series: s, node: tx, ref: s.NameRef})
		}
	}
	x := data[attr(xc(n, "dataId"), "val")]
	// Several series may share a data block; each gets its own values.
	take := func(dim *xDim) *Data {
		if dim == nil {
			return nil
		}
		d := *dim.data
		if r.points += d.Len(); r.points > maxPoints {
			r.exceed("data points")
			return nil
		}
		d.Numbers, d.Texts = slices.Clone(d.Numbers), slices.Clone(d.Texts)
		if d.Ref != "" {
			r.c.refs = append(r.c.refs, &cacheRef{data: &d, node: dim.node, ref: d.Ref})
		}
		return &d
	}
	s.Categories = take(x.strings)
	if x.size != nil {
		s.Values = take(x.size)
	} else {
		s.Values = take(x.values)
	}
	for e := range children(n) {
		if !e.Is(nsCX, "dataPt") || !r.extra() {
			continue
		}
		if i, err := strconv.Atoi(attr(e, "idx")); err == nil && i >= 0 {
			s.point(i).Format = xFormat(e)
		}
	}
	if l := xc(n, "dataLabels"); !l.IsZero() {
		v := xc(l, "visibility")
		s.Labels = &Labels{Value: truth(attr(v, "value")), Category: truth(attr(v, "categoryName")),
			SeriesName: truth(attr(v, "seriesName")), Position: attr(l, "pos"), Format: xFormat(l), Text: xText(l),
			Separator: text(xc(l, "separator")), FormatCode: attr(xc(l, "numFmt"), "formatCode")}
	}
	return s
}

func (r *reader) extendedTitle(t markup.Node) *Title {
	out := &Title{Overlay: truth(attr(t, "overlay")), Format: xFormat(t), Font: xText(t)}
	tx := xc(t, "tx")
	if rich := xc(tx, "rich"); !rich.IsZero() {
		if out.Font == nil {
			out.Font = &TextFormat{}
		}
		out.Text = richText(rich, out.Font)
	} else if d := xc(tx, "txData"); !d.IsZero() {
		out.Ref, out.Text = text(xc(d, "f")), text(xc(d, "v"))
		if out.Ref != "" {
			r.c.refs = append(r.c.refs, &cacheRef{title: out, node: d, ref: out.Ref})
		}
	}
	return out
}

func (r *reader) extendedAxis(n markup.Node) *Axis {
	a := &Axis{Kind: "value", Position: "left", Crosses: "autoZero", CrossBetween: "between",
		MajorTickMark: "none", MinorTickMark: "none", LabelPosition: "nextTo", LabelOffset: 100,
		Hidden: truth(attr(n, "hidden")), Format: xFormat(n), Text: xText(n)}
	a.ID, _ = strconv.Atoi(attr(n, "id"))
	if !xc(n, "catScaling").IsZero() {
		a.Kind, a.Position = "category", "bottom"
	}
	scaling := xc(n, "valScaling")
	for _, f := range []struct {
		name string
		to   *drawing.Opt[float64]
	}{{"min", &a.Min}, {"max", &a.Max}, {"majorUnit", &a.MajorUnit}, {"minorUnit", &a.MinorUnit}} {
		if v, ok := number(attr(scaling, f.name)); ok {
			*f.to = drawing.Set(v)
		}
	}
	if g := xc(n, "majorGridlines"); !g.IsZero() {
		a.MajorGridlines, a.GridlineFormat = true, xFormat(g)
	}
	if g := xc(n, "minorGridlines"); !g.IsZero() {
		a.MinorGridlines, a.MinorGridlineFormat = true, xFormat(g)
	}
	if m := xc(n, "majorTickMarks"); !m.IsZero() {
		a.MajorTickMark = TickMark(attr(m, "type"))
	}
	if xc(n, "tickLabels").IsZero() {
		a.LabelPosition = "none"
	}
	a.FormatCode = attr(xc(n, "numFmt"), "formatCode")
	a.SourceLinked = truth(attr(xc(n, "numFmt"), "sourceLinked"))
	if u := attr(xc(n, "units"), "unit"); u == "percentage" {
		a.FormatCode, a.SourceLinked = cmp.Or(a.FormatCode, "0%"), false
	} else {
		a.DisplayUnit = u
	}
	if t := xc(n, "title"); !t.IsZero() {
		a.Title = r.extendedTitle(t)
	}
	return a
}
