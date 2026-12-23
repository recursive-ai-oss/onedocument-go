package chart

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// addSecondaryAxes adds the hidden category axis and the value axis on the far
// side that a secondary group needs, and returns their ids.
func (e *Editor) addSecondaryAxes(w *writer) []string {
	used := map[string]bool{}
	var last markup.Node
	for _, a := range e.axisNodes() {
		used[val(a, "axId")], last = true, a
	}
	free := func(id int) int {
		for used[strconv.Itoa(id)] {
			id++
		}
		used[strconv.Itoa(id)] = true
		return id
	}
	x, y := free(idX2), free(idY2)
	primary, _ := e.pairs()
	kind := "catAx"
	if a := e.axisByID(primary[0]); !a.IsZero() {
		kind = a.LocalName()
	}
	xPos, yPos := "top", "right"
	if val(e.axisByID(primary[0]), "axPos") == "l" {
		xPos, yPos = "right", "top"
	}
	defs := []axisDef{
		{kind: kind, id: x, cross: y, position: xPos, spec: AxisSpec{Hidden: drawing.Set(true)}, line: true, between: "between"},
		{kind: "valAx", id: y, cross: x, position: yPos, spec: AxisSpec{Crosses: "max"}, between: "between"},
	}
	plot := e.plot()
	for _, d := range defs {
		// The axes of a plot area stand together after its charts.
		n, err := last.InsertXMLAfter(e.fragment(plot, w.axisXML(d)))
		if err == nil {
			last = n
		}
	}
	return []string{strconv.Itoa(x), strconv.Itoa(y)}
}

// RemoveSeries removes the i-th series, and with the last series of a type the
// group and the axes only it used. A chart keeps at least one series. The
// cells of an embedded workbook stay.
func (e *Editor) RemoveSeries(i int) (err error) {
	defer e.keep(&err)
	at, err := e.at(i)
	if err != nil {
		return err
	}
	all := e.series()
	if len(all) == 1 {
		return invalidSpec("a chart keeps at least one series")
	}
	in := 0
	for _, s := range all {
		if s.group == at.group {
			in++
		}
	}
	if typeOf(at.group) == Stock && in <= 3 {
		return invalidSpec("a stock chart has at least 3 series")
	}
	index := val(at.node, "idx")
	ids := axisIDs(at.group)
	if err := at.node.Remove(); err != nil {
		return err
	}
	e.changed = true
	if in == 1 {
		if err := at.group.Remove(); err != nil {
			return err
		}
		used := map[string]bool{}
		for _, g := range e.groupNodes() {
			for _, id := range axisIDs(g) {
				used[id] = true
			}
		}
		for _, id := range ids {
			if a := e.axisByID(id); !used[id] && !a.IsZero() {
				a.Remove()
			}
		}
	}
	// Legend entries name series by their index.
	var gone []markup.Node
	for n := range cc(e.chartNode(), "legend").Elements() {
		if n.Is(nsC, "legendEntry") && val(n, "idx") == index {
			gone = append(gone, n)
		}
	}
	for _, n := range gone {
		n.Remove()
	}
	return nil
}

var labelPositions = map[Type][]string{
	Column: {"ctr", "inBase", "inEnd", "outEnd"}, Bar: {"ctr", "inBase", "inEnd", "outEnd"},
	Line: {"b", "ctr", "l", "r", "t"}, Pie: {"bestFit", "ctr", "inEnd", "outEnd"},
}

// SetType draws the series as another type, stacked as grouping says; "" for
// either keeps it. Column, bar, line, area and radar charts change into each
// other, and pie into doughnut and back. Other changes, combination charts and
// 3-D charts fail with [diag.ErrUnsupported].
func (e *Editor) SetType(t Type, grouping Grouping) (err error) {
	defer e.keep(&err)
	groups := e.groupNodes()
	if len(groups) != 1 {
		return unsupportedSpec("the type of a combination chart cannot be changed")
	}
	old := groups[0]
	from := typeOf(old)
	if t == "" {
		t = from
	}
	if grouping == "" {
		switch val(old, "grouping") {
		case "stacked":
			grouping = Stacked
		case "percentStacked":
			grouping = PercentStacked
		default:
			grouping = Standard
		}
	}
	cartesian := func(t Type) bool { return t == Column || t == Bar || t == Line || t == Area || t == Radar }
	round := func(t Type) bool { return t == Pie || t == Doughnut }
	stacked := grouping == Stacked || grouping == PercentStacked
	switch {
	case !(cartesian(from) && cartesian(t) || round(from) && round(t)) || strings.Contains(old.LocalName(), "3D"):
		return unsupportedSpec("a " + string(from) + " chart cannot be turned into a " + string(t) + " chart")
	case grouping != Standard && !stacked, stacked && (round(t) || t == Radar):
		return invalidSpec("a " + string(t) + " chart has no such grouping")
	}
	markers := false
	for _, s := range e.series() {
		if m := cc(s.node, "marker"); !m.IsZero() && val(m, "symbol") != "none" {
			markers = true
		}
	}
	w := &writer{types: []Type{t}}
	w.s.Type, w.s.Grouping, w.s.Markers = t, grouping, markers
	if from == Radar && val(old, "radarStyle") == "filled" || t == Radar && from == Area {
		w.s.Style = "filled"
	}
	w.s.VaryColors = drawing.Set(flag(old, "varyColors", false))
	bars := func(t Type) bool { return t == Column || t == Bar }
	wasStacked := val(old, "grouping") == "stacked" || val(old, "grouping") == "percentStacked"
	if bars(from) && bars(t) && wasStacked == stacked {
		if v, ok := optInt(old, "gapWidth", 0, 500).Get(); ok {
			w.s.GapWidth = drawing.Set(v)
		}
		if v, ok := optInt(old, "overlap", -100, 100).Get(); ok {
			w.s.Overlap = drawing.Set(v)
		}
	}
	w.s.FirstSliceAngle = integer(old, "firstSliceAng", 0, 0, 360)
	if from == Doughnut {
		w.s.HoleSize = integer(old, "holeSize", 0, 0, 90)
	}
	allowed := labelPositions[t]
	if stacked {
		allowed = slices.DeleteFunc(slices.Clone(allowed), func(p string) bool { return p == "outEnd" })
	}
	fitLabels := func(labels markup.Node) {
		var gone []markup.Node
		for n := range labels.Descendants() {
			if n.Is(nsC, "dLblPos") && !slices.Contains(allowed, attr(n, "val")) {
				gone = append(gone, n)
			}
		}
		for _, n := range gone {
			n.Remove()
		}
	}
	var kept strings.Builder
	for i, s := range e.series() {
		ser := s.node
		drop := func(names ...string) {
			for _, name := range names {
				e.put(ser, serOrder, name)
			}
		}
		was := formatOf(cc(ser, "spPr"))
		index := integer(ser, "idx", i, 0, maxSeries)
		spec := SeriesSpec{}
		if was != nil {
			switch {
			case was.Fill.Kind == drawing.SolidFill:
				spec.Color = was.Fill.Color
			case was.HasLine && was.Line.Fill.Kind == drawing.SolidFill && !round(t):
				spec.Color = was.Line.Fill.Color
			}
		}
		w.series, w.first = []SeriesSpec{spec}, index
		// Lines and filled shapes are formatted differently; the colour stays.
		filledBefore := from != Line && !(from == Radar && val(old, "radarStyle") != "filled")
		if w.filled(t) != filledBefore && !round(t) {
			if f := w.seriesFormat(0); f != "" {
				e.put(ser, serOrder, "spPr", f)
			} else {
				drop("spPr")
			}
		}
		if !bars(t) {
			drop("invertIfNegative", "pictureOptions")
		} else if cc(ser, "invertIfNegative").IsZero() {
			e.put(ser, serOrder, "invertIfNegative", boolTag("invertIfNegative", false))
		}
		drop("shape")
		if t != Line && !(t == Radar && w.s.Style != "filled") {
			drop("marker")
		} else if cc(ser, "marker").IsZero() {
			e.put(ser, serOrder, "marker", w.marker(0))
		}
		if t != Line {
			drop("smooth")
		} else if cc(ser, "smooth").IsZero() {
			e.put(ser, serOrder, "smooth", boolTag("smooth", false))
		}
		if !round(t) {
			drop("explosion")
		}
		if t == Radar {
			drop("trendline", "errBars")
		}
		fitLabels(cc(ser, "dLbls"))
		kept.Write(ser.XML())
	}
	if labels := cc(old, "dLbls"); !labels.IsZero() {
		fitLabels(labels)
		kept.Write(labels.XML())
	}
	g := w.groupXML(&group{t: t, kept: kept.String()})
	if ids := axisIDs(old); len(ids) >= 2 {
		g = strings.Replace(g, intTag("axId", idX)+intTag("axId", idY), tag("axId", ids[0])+tag("axId", ids[1]), 1)
	}
	if _, err := old.ReplaceXML(e.fragment(e.plot(), g)); err != nil {
		return err
	}
	e.changed = true
	// Horizontal bars stand their categories up the left side.
	if (from == Bar) != (t == Bar) {
		x, y := "b", "l"
		if t == Bar {
			x, y = "l", "b"
		}
		if primary, _ := e.pairs(); len(primary) >= 2 {
			for i, id := range primary[:2] {
				if a := e.axisByID(id); !a.IsZero() {
					e.put(a, axisOrder, "axPos", tag("axPos", []string{x, y}[i]))
				}
			}
		}
	}
	return nil
}
