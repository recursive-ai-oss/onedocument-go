package chart

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// AxisRole names one of the four axes a chart may have.
type AxisRole int

// The axes. XAxis is the category axis, or the horizontal value axis of a
// scatter or bubble chart, and YAxis the value axis.
const (
	XAxis AxisRole = iota
	YAxis
	SecondaryXAxis
	SecondaryYAxis
)

// Editor changes a chart part where it stands: what a method does not name,
// extension lists and formatting among it, is left as it was. A method that
// fails changes nothing.
//
// Series are numbered from 0 in the order [Editor.Chart] has them, group by
// group.
type Editor struct {
	cfg     config
	opts    []Option
	doc     *markup.Document
	root    markup.Node
	strict  bool
	changed bool
	book    *book
}

// WithCells makes an [Editor] pass every [Values] that has a reference, and
// every reference for a name or a title (with text set), to resolve, which may
// rewrite the reference and fill in what the cells hold. The hubs give one for
// charts in workbooks.
func WithCells(resolve func(v *Values, text bool) error) Option {
	return option(func(c *config) { c.resolve = resolve })
}

// WithWorkbook gives an [Editor] the workbook embedded beside the chart of a
// document or presentation. Values given to the editor are written into it,
// and [Editor.Workbook] returns it as changed.
func WithWorkbook(data []byte) Option { return option(func(c *config) { c.workbook = data }) }

// Edit opens a classic chart part for changes. It fails as [Read] does, and
// with [diag.ErrUnsupported] for an extended chart.
func Edit(data []byte, opts ...Option) (*Editor, error) {
	c, err := Read(data, opts...)
	if err != nil {
		return nil, err
	}
	if c.Extended {
		return nil, unsupportedSpec("extended charts cannot be edited")
	}
	e := &Editor{opts: opts}
	for _, o := range opts {
		o.apply(&e.cfg)
	}
	if e.doc, err = markup.Parse(slices.Clone(data), markup.WithLimits(e.cfg.lim), markup.WithPart(e.cfg.part)); err != nil {
		return nil, err
	}
	e.root = e.doc.Root()
	ns, _ := e.root.LookupNamespace(e.root.Prefix())
	e.strict = strings.HasPrefix(ns, "http://purl.oclc.org/")
	if e.cfg.workbook != nil {
		if e.book, err = openBook(e.cfg.workbook, e.cfg.lim); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// Chart reads the chart as it stands now.
func (e *Editor) Chart() (*Chart, error) { return Read(e.doc.Bytes(), e.opts...) }

// Bytes returns the chart part.
func (e *Editor) Bytes() []byte { return e.doc.Bytes() }

// Changed reports whether any method has changed the chart.
func (e *Editor) Changed() bool { return e.changed }

// Workbook returns the embedded workbook given by [WithWorkbook] with what
// was written into it, or nil when nothing was.
func (e *Editor) Workbook() ([]byte, error) {
	if e.book == nil || !e.book.changed {
		return nil, nil
	}
	return e.book.bytes()
}

// ---- finding ----

func (e *Editor) chartNode() markup.Node { return cc(e.root, "chart") }
func (e *Editor) plot() markup.Node      { return cc(e.chartNode(), "plotArea") }

func (e *Editor) groupNodes() []markup.Node {
	var out []markup.Node
	for n := range children(e.plot()) {
		if n.Name().Space == nsC && strings.HasSuffix(n.LocalName(), "Chart") {
			out = append(out, n)
		}
	}
	return out
}

type editSeries struct {
	node, group markup.Node
}

func (e *Editor) series() []editSeries {
	var out []editSeries
	for _, g := range e.groupNodes() {
		for n := range children(g) {
			if n.Is(nsC, "ser") {
				out = append(out, editSeries{n, g})
			}
		}
	}
	return out
}

func (e *Editor) at(i int) (editSeries, error) {
	all := e.series()
	if i < 0 || i >= len(all) {
		return editSeries{}, invalidSpec("there is no series " + strconv.Itoa(i))
	}
	return all[i], nil
}

// typeOf is the type a chart-type element draws.
func typeOf(g markup.Node) Type {
	t := groupTypes[g.LocalName()]
	if t == Column && val(g, "barDir") == "bar" {
		return Bar
	}
	return t
}

func axisIDs(g markup.Node) []string {
	var out []string
	for n := range children(g) {
		if n.Is(nsC, "axId") {
			out = append(out, attr(n, "val"))
		}
	}
	return out
}

func (e *Editor) axisNodes() []markup.Node {
	var out []markup.Node
	for n := range children(e.plot()) {
		switch {
		case n.Is(nsC, "catAx"), n.Is(nsC, "valAx"), n.Is(nsC, "dateAx"), n.Is(nsC, "serAx"):
			out = append(out, n)
		}
	}
	return out
}

func (e *Editor) axisByID(id string) markup.Node {
	for _, a := range e.axisNodes() {
		if val(a, "axId") == id {
			return a
		}
	}
	return markup.Node{}
}

// pairs returns the ids of the primary axes and of the secondary ones, nil
// where there are none.
func (e *Editor) pairs() (primary, secondary []string) {
	for _, g := range e.groupNodes() {
		ids := axisIDs(g)
		switch {
		case len(ids) < 2:
		case primary == nil:
			primary = ids
		case secondary == nil && !slices.Contains(primary, ids[0]):
			secondary = ids
		}
	}
	return
}

// ---- writing ----

// fragment prepares one element, written with the prefixes c, a and r, for a
// place in the part.
func (e *Editor) fragment(at markup.Node, xml string) string {
	var decls strings.Builder
	for _, p := range [...]struct{ prefix, uri string }{{"c", nsC}, {"a", nsA}, {"r", nsR}} {
		if uri, ok := at.LookupNamespace(p.prefix); !ok || markup.Canonical(uri) != p.uri {
			decls.WriteString(" xmlns:" + p.prefix + `="` + p.uri + `"`)
		}
	}
	if decls.Len() > 0 {
		i := strings.IndexAny(xml, " />")
		xml = xml[:i] + decls.String() + xml[i:]
	}
	if e.strict {
		xml = strictXML(xml)
	}
	return xml
}

// The order of the children of the elements edited here (ECMA-376 Part 1,
// A.5.7).
var (
	chartOrder = []string{"title", "autoTitleDeleted", "pivotFmts", "view3D", "floor", "sideWall", "backWall", "plotArea",
		"legend", "plotVisOnly", "dispBlanksAs", "showDLblsOverMax", "extLst"}
	serOrder = []string{"idx", "order", "tx", "spPr", "invertIfNegative", "pictureOptions", "marker", "explosion", "dPt",
		"dLbls", "trendline", "errBars", "cat", "xVal", "val", "yVal", "shape", "smooth", "bubbleSize", "bubble3D", "extLst"}
	axisOrder = []string{"axId", "scaling", "delete", "axPos", "majorGridlines", "minorGridlines", "title", "numFmt",
		"majorTickMark", "minorTickMark", "tickLblPos", "spPr", "txPr", "crossAx", "crosses", "crossesAt", "auto",
		"crossBetween", "lblAlgn", "lblOffset", "baseTimeUnit", "majorUnit", "majorTimeUnit", "minorUnit", "minorTimeUnit",
		"dispUnits", "tickLblSkip", "tickMarkSkip", "noMultiLvlLbl", "extLst"}
	scalingOrder = []string{"logBase", "orientation", "max", "min", "extLst"}
)

// put replaces the children of parent called name with the elements given,
// keeping the order of the schema.
func (e *Editor) put(parent markup.Node, order []string, name string, elements ...string) {
	var old []markup.Node
	for n := range parent.Elements() {
		if n.Is(nsC, name) {
			old = append(old, n)
		}
	}
	var before markup.Node
	if len(old) > 0 {
		before = old[0]
	} else {
		rank := slices.Index(order, name)
		for n := range parent.Elements() {
			i := slices.Index(order, n.LocalName())
			if n.Name().Space != nsC {
				i = -1
			}
			if i > rank {
				before = n
				break
			}
		}
	}
	// The fragments are well formed and their prefixes declared, so the
	// inserts cannot fail.
	for _, x := range elements {
		x = e.fragment(parent, x)
		if before.IsZero() {
			parent.AppendXML(x)
		} else {
			before.InsertXMLBefore(x)
		}
	}
	for _, n := range old {
		n.Remove()
	}
	e.changed = true
}

// ---- title and legend ----

// SetTitle sets the title; "" removes it. The formatting of a title there was
// stays.
func (e *Editor) SetTitle(text string) error {
	chart := e.chartNode()
	title := cc(chart, "title")
	switch {
	case text == "":
		e.put(chart, chartOrder, "title")
		e.put(chart, chartOrder, "autoTitleDeleted", boolTag("autoTitleDeleted", true))
		return nil
	case title.IsZero():
		e.put(chart, chartOrder, "title", wrap("title", richXML(text)+boolTag("overlay", false)+textXML(titleText)))
	default:
		e.put(title, []string{"tx", "layout", "overlay", "spPr", "txPr", "extLst"}, "tx", retitle(cc(title, "tx"), text))
	}
	e.put(chart, chartOrder, "autoTitleDeleted", boolTag("autoTitleDeleted", false))
	return nil
}

// retitle is a c:tx with the text, formatted as the first run of old was.
func retitle(old markup.Node, text string) string {
	rich := cc(old, "rich")
	p := ac(rich, "p")
	keep := func(n markup.Node, def string) string {
		if n.IsZero() {
			return def
		}
		return string(n.XML())
	}
	body := keep(ac(rich, "bodyPr"), "<a:bodyPr/>")
	pPr := keep(ac(p, "pPr"), "<a:pPr><a:defRPr/></a:pPr>")
	rPr := keep(ac(ac(p, "r"), "rPr"), `<a:rPr lang="en-US"/>`)
	var b strings.Builder
	b.WriteString("<c:tx><c:rich>" + body + "<a:lstStyle/>")
	for line := range strings.SplitSeq(text, "\n") {
		b.WriteString("<a:p>" + pPr + "<a:r>" + rPr + "<a:t>" + escape(line) + "</a:t></a:r></a:p>")
	}
	b.WriteString("</c:rich></c:tx>")
	return b.String()
}

// SetTitleRef takes the title from a cell. It needs a chart in a workbook.
func (e *Editor) SetTitleRef(ref string) error {
	v, err := e.text(ref)
	if err != nil {
		return err
	}
	chart := e.chartNode()
	text := strings.Join(v.Texts, " ")
	if title := cc(chart, "title"); title.IsZero() {
		e.put(chart, chartOrder, "title", titleXML(text, v.Ref))
	} else {
		tx := titleXML(text, v.Ref)
		tx = tx[strings.Index(tx, "<c:tx>"):strings.Index(tx, "<c:overlay")]
		e.put(title, []string{"tx", "layout", "overlay", "spPr", "txPr", "extLst"}, "tx", tx)
	}
	e.put(chart, chartOrder, "autoTitleDeleted", boolTag("autoTitleDeleted", false))
	return nil
}

// SetLegend moves the legend, adds it, or with [LegendNone] removes it.
// [LegendAuto] puts it at the bottom.
func (e *Editor) SetLegend(position LegendPosition) error {
	if position == LegendAuto {
		position = LegendBottom
	}
	chart := e.chartNode()
	legend := cc(chart, "legend")
	switch {
	case position == LegendNone:
		e.put(chart, chartOrder, "legend")
	case legendCodes[position] == "":
		return invalidSpec("unknown legend position")
	case legend.IsZero():
		e.put(chart, chartOrder, "legend", legendElement(position, false))
	default:
		order := []string{"legendPos", "legendEntry", "layout", "overlay", "spPr", "txPr", "extLst"}
		e.put(legend, order, "legendPos", tag("legendPos", legendCodes[position]))
		e.put(legend, order, "layout")
	}
	return nil
}

// ---- axes ----

// SetAxis sets what a gives of an axis and leaves the rest. It fails when the
// chart has no such axis.
func (e *Editor) SetAxis(role AxisRole, a AxisSpec) error {
	if err := checkAxis(&a); err != nil {
		return err
	}
	n, err := e.axis(role)
	if err != nil {
		return err
	}
	kind := n.LocalName()
	if a.Date && kind != "dateAx" {
		return unsupportedSpec("a category axis cannot be turned into a date axis")
	}
	scaling := cc(n, "scaling")
	lo, hasLo := number(val(scaling, "min"))
	hi, hasHi := number(val(scaling, "max"))
	if v, ok := a.Min.Get(); ok {
		lo, hasLo = v, true
	}
	if v, ok := a.Max.Get(); ok {
		hi, hasHi = v, true
	}
	if hasLo && hasHi && lo >= hi {
		return invalidSpec("an axis minimum is below its maximum")
	}
	order := axisOrder
	if a.LogBase != 0 {
		e.put(scaling, scalingOrder, "logBase", floatTag("logBase", a.LogBase))
	}
	if v, ok := a.Reverse.Get(); ok {
		e.put(scaling, scalingOrder, "orientation", tag("orientation", map[bool]string{false: "minMax", true: "maxMin"}[v]))
	}
	if v, ok := a.Max.Get(); ok {
		e.put(scaling, scalingOrder, "max", floatTag("max", v))
	}
	if v, ok := a.Min.Get(); ok {
		e.put(scaling, scalingOrder, "min", floatTag("min", v))
	}
	if v, ok := a.Hidden.Get(); ok {
		e.put(n, order, "delete", boolTag("delete", v))
	}
	if a.Position != "" {
		e.put(n, order, "axPos", tag("axPos", positionCodes[a.Position]))
	}
	for _, g := range []struct {
		name string
		on   drawing.Opt[bool]
		pct  int32
	}{{"majorGridlines", a.MajorGridlines, 15000}, {"minorGridlines", a.MinorGridlines, 5000}} {
		v, ok := g.on.Get()
		switch {
		case !ok:
		case !v:
			e.put(n, order, g.name)
		case cc(n, g.name).IsZero():
			e.put(n, order, g.name, gridXML(g.name, g.pct))
		}
	}
	if a.Title != "" {
		if title := cc(n, "title"); title.IsZero() {
			e.put(n, order, "title", axisTitleXML(a.Title))
		} else {
			e.put(title, []string{"tx", "layout", "overlay", "spPr", "txPr", "extLst"}, "tx", retitle(cc(title, "tx"), a.Title))
		}
	}
	if a.NumberFormat != "" {
		e.put(n, order, "numFmt", `<c:numFmt formatCode="`+escape(a.NumberFormat)+`" sourceLinked="0"/>`)
	}
	for _, t := range [...][2]string{{"majorTickMark", a.MajorTickMark}, {"minorTickMark", a.MinorTickMark}, {"tickLblPos", a.LabelPosition}} {
		if t[1] != "" {
			e.put(n, order, t[0], tag(t[0], t[1]))
		}
	}
	if a.Format != nil {
		e.put(n, order, "spPr", spPrXML(a.Format))
	}
	if a.Text != nil {
		e.put(n, order, "txPr", textXML(merged(TextFormat{Size: drawing.Set(9.0), Color: muted(65000)}, a.Text)))
	}
	if v, ok := a.CrossesAt.Get(); ok {
		e.put(n, order, "crosses")
		e.put(n, order, "crossesAt", floatTag("crossesAt", v))
	} else if a.Crosses != "" {
		e.put(n, order, "crossesAt")
		e.put(n, order, "crosses", tag("crosses", a.Crosses))
	}
	if kind == "valAx" || kind == "dateAx" {
		if v, ok := a.MajorUnit.Get(); ok {
			e.put(n, order, "majorUnit", floatTag("majorUnit", v))
		}
		if v, ok := a.MinorUnit.Get(); ok {
			e.put(n, order, "minorUnit", floatTag("minorUnit", v))
		}
	}
	if a.LabelSkip > 0 && (kind == "catAx" || kind == "serAx") {
		e.put(n, order, "tickLblSkip", intTag("tickLblSkip", a.LabelSkip))
	}
	return nil
}

func (e *Editor) axis(role AxisRole) (markup.Node, error) {
	primary, secondary := e.pairs()
	ids := primary
	if role == SecondaryXAxis || role == SecondaryYAxis {
		ids = secondary
	}
	if role >= XAxis && role <= SecondaryYAxis && len(ids) >= 2 {
		if n := e.axisByID(ids[int(role)%2]); !n.IsZero() {
			return n, nil
		}
	}
	return markup.Node{}, invalidSpec("the chart has no such axis")
}

// ResetAxisScale makes the minimum, maximum and units of an axis automatic
// again.
func (e *Editor) ResetAxisScale(role AxisRole) error {
	n, err := e.axis(role)
	if err != nil {
		return err
	}
	scaling := cc(n, "scaling")
	e.put(scaling, scalingOrder, "max")
	e.put(scaling, scalingOrder, "min")
	e.put(n, axisOrder, "majorUnit")
	e.put(n, axisOrder, "minorUnit")
	return nil
}

// ---- data ----

// text resolves a reference for a name or a title.
func (e *Editor) text(ref string) (Values, error) {
	v := Ref(ref)
	if e.cfg.resolve == nil {
		if e.embedded() {
			return v, errNoCells
		}
		return v, nil
	}
	err := e.cfg.resolve(&v, true)
	return v, err
}

// embedded reports a chart whose data is in a workbook of its own.
func (e *Editor) embedded() bool { return !cc(e.root, "externalData").IsZero() }

// prepare checks and resolves values before anything is changed.
func (e *Editor) prepare(v *Values) error {
	if v.isZero() {
		return nil
	}
	switch {
	case e.cfg.resolve != nil:
		if v.Ref != "" {
			return e.cfg.resolve(v, false)
		}
	case e.book != nil || e.embedded():
		if v.Ref != "" {
			return errNoCells
		}
		if e.book == nil {
			return invalidSpec("the data of this chart is in a workbook: the editor needs it (WithWorkbook)")
		}
	}
	return nil
}

// keepFormat returns v with the format of the cache it replaces where it has
// none of its own.
func keepFormat(v Values, old markup.Node) Values {
	if v.Format == "" && v.Texts == nil {
		for n := range old.Descendants() {
			if n.Is(nsC, "formatCode") {
				v.Format = n.Text()
				break
			}
		}
	}
	return v
}

// refOf is the reference of a c:cat, c:val or their like.
func refOf(n markup.Node) string {
	for r := range children(n) {
		if f := cc(r, "f"); !f.IsZero() {
			return f.Text()
		}
	}
	return ""
}

// setData puts values into the c:cat, c:val or their like of a series, writing
// them into the embedded workbook first.
// others are the references whose cells must stay as they are.
func (e *Editor) setData(ser markup.Node, name string, v Values, numeric bool, others []string) error {
	old := cc(ser, name)
	v = keepFormat(v, old)
	if e.book != nil && v.Ref == "" {
		ref, err := e.book.write(refOf(old), v, others)
		if err != nil {
			return err
		}
		v.Ref = ref
	}
	e.put(ser, serOrder, name, wrap(name, dataXML(v, numeric)))
	return nil
}

// refsBesides lists the references of the chart other than the one of the
// child of ser called name.
func (e *Editor) refsBesides(ser markup.Node, name string) []string {
	skip := cc(ser, name)
	var out []string
	for _, s := range e.series() {
		for n := range children(s.node) {
			if n == skip {
				continue
			}
			if r := refOf(n); r != "" {
				out = append(out, r)
			}
		}
	}
	return out
}

func (e *Editor) setName(ser markup.Node, name, ref string) error {
	if ref != "" {
		v, err := e.text(ref)
		if err != nil {
			return err
		}
		e.put(ser, serOrder, "tx", nameXML(strings.Join(v.Texts, " "), v.Ref))
		return nil
	}
	if e.book != nil {
		old := refOf(cc(ser, "tx"))
		if old == "" {
			values := "val"
			if cc(ser, values).IsZero() {
				values = "yVal"
			}
			old = e.book.header(refOf(cc(ser, values)))
		}
		if old != "" {
			if err := e.book.setText(old, name); err != nil {
				return err
			}
			e.put(ser, serOrder, "tx", nameXML(name, old))
			return nil
		}
	}
	e.put(ser, serOrder, "tx", nameXML(name, ""))
	return nil
}

// SetCategories gives every series the categories, or the x values.
func (e *Editor) SetCategories(v Values) error {
	if err := e.prepare(&v); err != nil {
		return err
	}
	all := e.series()
	if v.isZero() || len(all) == 0 {
		return invalidSpec("there are no categories, or no series")
	}
	// The cells of the other data stay; those of the categories are all
	// replaced.
	var others []string
	for _, s := range all {
		for n := range children(s.node) {
			if r := refOf(n); r != "" && n.LocalName() != "cat" && n.LocalName() != "xVal" {
				others = append(others, r)
			}
		}
	}
	ref := ""
	for _, s := range all {
		t := typeOf(s.group)
		name := "cat"
		if pointsType(t) {
			name = "xVal"
		}
		u := v
		if ref != "" {
			u.Ref = ref
			e.put(s.node, serOrder, name, wrap(name, dataXML(u, false)))
			continue
		}
		if err := e.setData(s.node, name, u, false, others); err != nil {
			return err
		}
		if e.book != nil {
			ref = refOf(cc(s.node, name))
		}
	}
	return nil
}

// SetSeries changes the i-th series by what s gives: its name, values,
// categories and sizes, colour and formatting, marker, labels, points, trend
// lines and error bars. A nil or zero field leaves what there is; an empty,
// non-nil Points, Trendlines or ErrorBars removes them, and Labels with
// Deleted set hides the labels. Smooth, Explosion and InvertIfNegative are only
// ever turned on. The type and axes of one series cannot be changed: remove it
// and add it again.
func (e *Editor) SetSeries(i int, s SeriesSpec) error {
	at, err := e.at(i)
	if err != nil {
		return err
	}
	t := typeOf(at.group)
	if s.Type != "" && s.Type != t || s.Secondary {
		return unsupportedSpec("the type and axes of a series cannot be changed")
	}
	if err := checkSeries(&s, t); err != nil {
		return err
	}
	x := s.Categories
	if pointsType(t) && !s.XValues.isZero() {
		x = s.XValues
	}
	for _, v := range []*Values{&x, &s.Values, &s.Sizes} {
		if err := e.prepare(v); err != nil {
			return err
		}
	}
	if s.NameRef != "" {
		if _, err := e.text(s.NameRef); err != nil {
			return err
		}
	}
	ser := at.node
	if s.Name != "" || s.NameRef != "" {
		if err := e.setName(ser, s.Name, s.NameRef); err != nil {
			return err
		}
	}
	xName, yName := "cat", "val"
	if pointsType(t) {
		xName, yName = "xVal", "yVal"
	}
	if !x.isZero() {
		if err := e.setData(ser, xName, x, pointsType(t), e.refsBesides(ser, xName)); err != nil {
			return err
		}
	}
	if !s.Values.isZero() {
		if err := e.setData(ser, yName, s.Values, true, e.refsBesides(ser, yName)); err != nil {
			return err
		}
	}
	if !s.Sizes.isZero() && t == Bubble {
		if err := e.setData(ser, "bubbleSize", s.Sizes, true, e.refsBesides(ser, "bubbleSize")); err != nil {
			return err
		}
	}
	w := &writer{series: []SeriesSpec{s}, types: []Type{t}, first: integer(ser, "idx", i, 0, maxSeries)}
	w.s.Style = val(at.group, "radarStyle")
	if t == Scatter {
		// A scatter series that shows no line stays without one.
		w.s.Style = "lineMarker"
		if f := spPr(ser); f != nil && f.HasLine && f.Line.Fill.Kind == drawing.NoFill {
			w.s.Style = "marker"
		}
	}
	if s.Color.IsSet() || s.Format != nil {
		if f := w.seriesFormat(0); f != "" {
			e.put(ser, serOrder, "spPr", f)
		}
		if s.Color.IsSet() && s.Marker == nil && !cc(ser, "marker").IsZero() && val(cc(ser, "marker"), "symbol") != "none" {
			m := cc(ser, "marker")
			e.put(m, []string{"symbol", "size", "spPr", "extLst"}, "spPr", spPrXML(w.markerFormat(0)))
		}
	}
	if s.Marker != nil && (t == Line || t == Scatter || t == Radar) {
		e.put(ser, serOrder, "marker", w.marker(0))
	}
	if s.Smooth && (t == Line || t == Scatter) {
		e.put(ser, serOrder, "smooth", boolTag("smooth", true))
	}
	if s.Explosion > 0 && circularType(t) {
		e.put(ser, serOrder, "explosion", intTag("explosion", s.Explosion))
	}
	if s.InvertIfNegative && (t == Column || t == Bar || t == Bubble) {
		e.put(ser, serOrder, "invertIfNegative", boolTag("invertIfNegative", true))
	}
	if s.Points != nil && t != Surface {
		points := slices.Clone(s.Points)
		slices.SortStableFunc(points, func(a, b *DataPoint) int { return a.Index - b.Index })
		var list []string
		for _, p := range points {
			list = append(list, pointXML(p, t))
		}
		e.put(ser, serOrder, "dPt", list...)
	}
	if s.Labels != nil && t != Surface {
		e.put(ser, serOrder, "dLbls", labelsXML(s.Labels))
	}
	if s.Trendlines != nil {
		var list []string
		for _, l := range s.Trendlines {
			list = append(list, trendlineXML(l))
		}
		e.put(ser, serOrder, "trendline", list...)
	}
	if s.ErrorBars != nil {
		var list []string
		for _, b := range s.ErrorBars {
			list = append(list, errorBarsXML(b, t))
		}
		e.put(ser, serOrder, "errBars", list...)
	}
	return nil
}

func combines(t Type) bool {
	return t == Column || t == Line || t == Area || t == Scatter || t == Stock
}

// AddSeries adds a series. Without categories of its own it shares those of
// the first series. A Type or Secondary that no series has yet makes the chart
// a combination chart, with secondary axes where asked for.
func (e *Editor) AddSeries(s SeriesSpec) error {
	all := e.series()
	if len(all) == 0 {
		return unsupportedSpec("the chart has no series to add to")
	}
	if len(all) >= maxNewSeries {
		return invalidSpec("a chart has at most 255 series")
	}
	primary, secondary := e.pairs()
	t := s.Type
	if t == "" {
		t = typeOf(all[0].group)
	}
	if !knownType(t) {
		return unsupportedSpec("series of type " + strconv.Quote(string(t)) + " cannot be made")
	}
	var host markup.Node
	for _, g := range e.groupNodes() {
		ids := axisIDs(g)
		second := len(ids) > 0 && len(primary) > 0 && !slices.Contains(primary, ids[0])
		if typeOf(g) == t && second == s.Secondary {
			host = g
			break
		}
	}
	if host.IsZero() {
		for _, g := range e.groupNodes() {
			if !combines(t) || !combines(typeOf(g)) || strings.Contains(g.LocalName(), "3D") || primary == nil {
				return invalidSpec("a " + string(t) + " series cannot join this chart")
			}
		}
	}
	if t == Stock && !host.IsZero() {
		n := 0
		for _, o := range all {
			if o.group == host {
				n++
			}
		}
		if n >= 4 {
			return invalidSpec("a stock chart has at most 4 series")
		}
	}
	if err := checkSeries(&s, t); err != nil {
		return err
	}
	if s.Values.isZero() || t == Bubble && s.Sizes.isZero() {
		return invalidSpec("a series needs values, and a bubble series sizes")
	}
	x := s.Categories
	if pointsType(t) && !s.XValues.isZero() {
		x = s.XValues
	}
	for _, v := range []*Values{&x, &s.Values, &s.Sizes} {
		if err := e.prepare(v); err != nil {
			return err
		}
	}
	name := Values{}
	if s.NameRef != "" {
		var err error
		if name, err = e.text(s.NameRef); err != nil {
			return err
		}
		s.NameRef, s.Name = name.Ref, strings.Join(name.Texts, " ")
	}
	first := 0
	for _, o := range all {
		first = max(first, integer(o.node, "idx", 0, 0, 1<<20)+1, integer(o.node, "order", 0, 0, 1<<20)+1)
	}
	xName, yName := "cat", "val"
	if pointsType(t) {
		xName, yName = "xVal", "yVal"
	}
	// The values the series is made with; those for the workbook are written
	// into it after the series is in place.
	made := s
	made.Type, made.Categories, made.XValues = "", Values{}, Values{}
	if !x.isZero() {
		made.Categories = x
	}
	w := &writer{series: []SeriesSpec{made}, types: []Type{t}, first: first}
	w.s.Type = t
	if !host.IsZero() {
		w.s.Style = val(host, "radarStyle")
		w.s.ThreeD = strings.Contains(host.LocalName(), "3D")
		if t == Line {
			w.s.Markers = val(cc(cc(host, "ser"), "marker"), "symbol") != "none" && !cc(cc(host, "ser"), "marker").IsZero()
		}
	}
	if t == Scatter {
		w.s.Style = "lineMarker"
	}
	// The categories of the first series, where it has none of its own.
	shared := ""
	if x.isZero() {
		for _, name := range []string{"cat", "xVal"} {
			if old := cc(all[0].node, name); !old.IsZero() {
				shared = string(old.XML())
				shared = shared[strings.IndexByte(shared, '>')+1 : strings.LastIndexByte(shared, '<')]
				break
			}
		}
	}
	xml := w.seriesXML(0)
	if host.IsZero() {
		var ids []string
		if s.Secondary {
			ids = secondary
		} else {
			ids = primary
		}
		if ids == nil {
			ids = e.addSecondaryAxes(w)
		}
		g := w.groupXML(&group{t: t, series: []int{0}})
		// The group holds the series; its axes are those chosen.
		g = strings.Replace(g, intTag("axId", idX)+intTag("axId", idY), tag("axId", ids[0])+tag("axId", ids[1]), 1)
		groups := e.groupNodes()
		last := groups[len(groups)-1]
		if _, err := last.InsertXMLAfter(e.fragment(e.plot(), g)); err != nil {
			return err
		}
		e.changed = true
	} else {
		var last markup.Node
		for n := range host.Elements() {
			if n.Is(nsC, "ser") {
				last = n
			}
		}
		if _, err := last.InsertXMLAfter(e.fragment(host, xml)); err != nil {
			return err
		}
		e.changed = true
	}
	var ser markup.Node
	for _, o := range e.series() {
		if integer(o.node, "idx", -1, 0, 1<<30) == first {
			ser = o.node
		}
	}
	if shared != "" {
		e.put(ser, serOrder, xName, wrap(xName, shared))
	}
	if e.book != nil {
		if !x.isZero() {
			e.put(ser, serOrder, xName)
			if err := e.setData(ser, xName, x, pointsType(t), e.refsBesides(ser, xName)); err != nil {
				return err
			}
		}
		e.put(ser, serOrder, yName)
		if err := e.setData(ser, yName, s.Values, true, e.refsBesides(ser, yName)); err != nil {
			return err
		}
		if t == Bubble {
			e.put(ser, serOrder, "bubbleSize")
			if err := e.setData(ser, "bubbleSize", s.Sizes, true, e.refsBesides(ser, "bubbleSize")); err != nil {
				return err
			}
		}
		if s.Name != "" && s.NameRef == "" {
			e.put(ser, serOrder, "tx")
			return e.setName(ser, s.Name, "")
		}
	}
	return nil
}
