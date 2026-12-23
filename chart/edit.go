package chart

import (
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/charthook"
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
// fails changes nothing and is remembered: see [Editor.Err].
//
// Series are numbered from 0 in the order [Editor.Read] has them, group by
// group.
type Editor struct {
	cfg     config
	opts    []Option
	doc     *markup.Document
	root    markup.Node
	strict  bool
	changed bool
	book    *book
	err     error
}

// Err returns the error of the first method that failed, or nil. The Edit of a
// chart in a workbook, document or presentation returns it and writes nothing,
// whether or not its function passed the error on.
func (e *Editor) Err() error { return e.err }

// keep remembers the first failure of a method.
func (e *Editor) keep(err *error) {
	if e.err == nil {
		e.err = *err
	}
}

// withCells makes an [Editor] pass every [Values] that has a reference, and
// every reference for a name or a title (with text set), to resolve, which may
// rewrite the reference and fill in what the cells hold. Workbooks use it
// through package internal/charthook.
func withCells(resolve func(v *Values, text bool) error) Option {
	return option(func(c *config) { c.resolve = resolve })
}

func init() {
	charthook.Cells, charthook.Embedded = withCells, marshalEmbedded
}

// WithWorkbook gives an [Editor] the workbook embedded beside the chart of a
// document or presentation. Values given to the editor are written into it,
// and [Editor.Workbook] returns it as changed. Only [Edit] uses it.
func WithWorkbook(data []byte) Option { return option(func(c *config) { c.workbook = data }) }

// Edit opens a classic chart part for changes. It fails as [Read] does, and
// with [diag.ErrUnsupported] for an extended chart. It uses the options
// [WithLimits] and [WithWorkbook].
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

// Read reads the chart as it stands now.
func (e *Editor) Read() (*Chart, error) { return Read(e.doc.Bytes(), e.opts...) }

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
func (e *Editor) SetTitle(text string) (err error) {
	defer e.keep(&err)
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
func (e *Editor) SetTitleRef(ref string) (err error) {
	defer e.keep(&err)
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
func (e *Editor) SetLegend(position LegendPosition) (err error) {
	defer e.keep(&err)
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

// SetAxis sets what a gives of an axis and leaves the rest. An [drawing.Opt]
// that is set to 0, "" or false takes the thing away or makes it automatic
// again:
//
//	e.SetAxis(chart.YAxis, chart.AxisSpec{LogBase: drawing.Set(0.0), Title: drawing.Set("")})
//
// The minimum, maximum and units are made automatic by
// [Editor.ResetAxisScale]. SetAxis fails when the chart has no such axis, when
// a gives something the axis cannot have (a scale or a log base on a category
// axis, a label skip on a value axis, both Crosses and CrossesAt), with
// [diag.ErrInvalid], and for Date, which only a new chart takes, with
// [diag.ErrUnsupported].
func (e *Editor) SetAxis(role AxisRole, a AxisSpec) (err error) {
	defer e.keep(&err)
	if err := checkAxis(&a); err != nil {
		return err
	}
	n, err := e.axis(role)
	if err != nil {
		return err
	}
	kind := n.LocalName()
	scale := kind == "valAx" || kind == "dateAx"
	_, hasMin := a.Min.Get()
	_, hasMax := a.Max.Get()
	_, hasMajor := a.MajorUnit.Get()
	_, hasMinor := a.MinorUnit.Get()
	_, hasAt := a.CrossesAt.Get()
	switch {
	case a.Date:
		return unsupportedSpec("only a new chart takes AxisSpec.Date: an axis does not change between categories and dates")
	case !scale && (hasMin || hasMax || hasMajor || hasMinor):
		return invalidSpec("a category or series axis has no minimum, maximum or units")
	case a.LogBase.Or(0) != 0 && kind != "valAx":
		return invalidSpec("only a value axis can be logarithmic")
	case a.LabelSkip.Or(0) != 0 && scale:
		return invalidSpec("only category and series axes skip labels")
	case a.Crosses != "" && hasAt:
		return invalidSpec("an axis crosses at Crosses or at CrossesAt, not both")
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
	if v, ok := a.LogBase.Get(); ok {
		if v == 0 {
			e.put(scaling, scalingOrder, "logBase")
		} else {
			e.put(scaling, scalingOrder, "logBase", floatTag("logBase", v))
		}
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
		e.put(n, order, "axPos", tag("axPos", positionCodes[string(a.Position)]))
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
	if text, ok := a.Title.Get(); ok {
		switch title := cc(n, "title"); {
		case text == "":
			e.put(n, order, "title")
		case title.IsZero():
			e.put(n, order, "title", axisTitleXML(text))
		default:
			e.put(title, []string{"tx", "layout", "overlay", "spPr", "txPr", "extLst"}, "tx", retitle(cc(title, "tx"), text))
		}
	}
	if code, ok := a.FormatCode.Get(); ok {
		switch {
		case code != "":
			e.put(n, order, "numFmt", `<c:numFmt formatCode="`+escape(code)+`" sourceLinked="0"/>`)
		case kind == "serAx":
			e.put(n, order, "numFmt")
		default:
			// The labels follow the data again, as those of a new chart do.
			linked := "General"
			if kind == "dateAx" {
				linked = "m/d/yyyy"
			} else if kind == "valAx" && e.percentAxis(val(n, "axId")) {
				linked = "0%"
			}
			e.put(n, order, "numFmt", `<c:numFmt formatCode="`+linked+`" sourceLinked="1"/>`)
		}
	}
	for _, t := range [...][2]string{{"majorTickMark", string(a.MajorTickMark)}, {"minorTickMark", string(a.MinorTickMark)},
		{"tickLblPos", string(a.LabelPosition)}} {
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
		e.put(n, order, "crosses", tag("crosses", string(a.Crosses)))
	}
	if kind == "valAx" || kind == "dateAx" {
		if v, ok := a.MajorUnit.Get(); ok {
			e.put(n, order, "majorUnit", floatTag("majorUnit", v))
		}
		if v, ok := a.MinorUnit.Get(); ok {
			e.put(n, order, "minorUnit", floatTag("minorUnit", v))
		}
	}
	if v, ok := a.LabelSkip.Get(); ok && !scale {
		if v == 0 {
			e.put(n, order, "tickLblSkip")
		} else {
			e.put(n, order, "tickLblSkip", intTag("tickLblSkip", v))
		}
	}
	return nil
}

// percentAxis reports the value axis of series stacked to 100 percent.
func (e *Editor) percentAxis(id string) bool {
	return slices.ContainsFunc(e.groupNodes(), func(g markup.Node) bool {
		return val(g, "grouping") == "percentStacked" && slices.Contains(axisIDs(g), id)
	})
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
func (e *Editor) ResetAxisScale(role AxisRole) (err error) {
	defer e.keep(&err)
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
	if v.FormatCode == "" && v.Texts == nil {
		for n := range old.Descendants() {
			if n.Is(nsC, "formatCode") {
				v.FormatCode = n.Text()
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
func (e *Editor) SetCategories(v Values) (err error) {
	defer e.keep(&err)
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
// categories and sizes, colour and formatting, marker, smoothing, explosion,
// inversion, labels, points, trend lines and error bars. A field that is unset,
// nil or zero leaves what there is. Smooth, Explosion and InvertIfNegative set
// to false or 0 turn the thing off, an empty, non-nil Points, Trendlines or
// ErrorBars removes them, and Labels with Deleted set hides the labels.
// [Editor.ResetSeriesFormat] makes colour, format and marker automatic again.
//
// The colour, format, explosion and inversion of a series also replace those of
// its single points, unless Points is given. SetSeries fails with
// [diag.ErrInvalid] when s gives something a series of this type cannot have,
// such as smoothing on columns, or a colour that would show nowhere. The type
// and axes of one series cannot be changed: remove it and add it again.
func (e *Editor) SetSeries(i int, s SeriesSpec) (err error) {
	defer e.keep(&err)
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
	if err := applies(&s, t); err != nil {
		return err
	}
	if err := e.colorShows(&s, at, t); err != nil {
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
	w := e.writerFor(at, s)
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
	if v, ok := s.Smooth.Get(); ok && (t == Line || t == Scatter || t == Stock) {
		e.put(ser, serOrder, "smooth", boolTag("smooth", v))
	}
	if v, ok := s.Explosion.Get(); ok && circularType(t) {
		if v == 0 {
			e.put(ser, serOrder, "explosion")
		} else {
			e.put(ser, serOrder, "explosion", intTag("explosion", v))
		}
	}
	if v, ok := s.InvertIfNegative.Get(); ok && invertible(t) {
		e.put(ser, serOrder, "invertIfNegative", boolTag("invertIfNegative", v))
	}
	if s.Points == nil {
		e.overPoints(ser, s, t)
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

// writerFor is a writer for one series of the chart as s describes it.
func (e *Editor) writerFor(at editSeries, s SeriesSpec) *writer {
	t := typeOf(at.group)
	w := &writer{series: []SeriesSpec{s}, types: []Type{t}, first: integer(at.node, "idx", 0, 0, maxSeries)}
	w.s.Type = t
	w.s.ThreeD = strings.Contains(at.group.LocalName(), "3D")
	w.s.Style = ChartStyle(val(at.group, "radarStyle"))
	if v := cc(at.group, "varyColors"); !v.IsZero() {
		w.s.VaryColors = drawing.Set(flag(at.group, "varyColors", true))
	}
	if t == Scatter {
		// A scatter series that shows no line stays without one.
		w.s.Style = StyleLineMarker
		if noLineShows(at.node) {
			w.s.Style = StyleMarker
		}
	}
	return w
}

func noLineShows(ser markup.Node) bool {
	f := spPr(ser)
	return f != nil && f.HasLine && f.Line.Fill.Kind == drawing.NoFill
}

func markerShows(ser markup.Node) bool {
	m := cc(ser, "marker")
	return !m.IsZero() && val(m, "symbol") != "none"
}

// invertible reports the types whose negative values can be inverted.
func invertible(t Type) bool { return t == Column || t == Bar || t == Bubble }

// applies refuses what a series of type t cannot have, so that nothing given
// to an editor is dropped.
func applies(s *SeriesSpec, t Type) error {
	points := pointsType(t)
	switch {
	case !points && !s.XValues.isZero():
		return invalidSpec("only scatter and bubble series have x values")
	case points && !s.XValues.isZero() && !s.Categories.isZero():
		return invalidSpec("a scatter or bubble series takes XValues or Categories, not both")
	case t != Bubble && !s.Sizes.isZero():
		return invalidSpec("only bubble series have sizes")
	case s.Marker != nil && t != Line && t != Scatter && t != Radar:
		return invalidSpec("a " + string(t) + " series has no marker")
	case is(s.Smooth) && t != Line && t != Scatter:
		return invalidSpec("a " + string(t) + " series is not smoothed")
	case s.Explosion.Or(0) != 0 && !circularType(t):
		return invalidSpec("only the slices of a pie or doughnut explode")
	case is(s.InvertIfNegative) && !invertible(t):
		return invalidSpec("a " + string(t) + " series has no bars to invert")
	case t == Surface && (len(s.Points) > 0 || s.Labels != nil):
		return invalidSpec("a surface series has no points or labels of its own")
	}
	return nil
}

// colorShows refuses a colour that neither the line or fill nor a marker of
// the series would take.
func (e *Editor) colorShows(s *SeriesSpec, at editSeries, t Type) error {
	if !s.Color.IsSet() {
		return nil
	}
	drawn := s.Format == nil && t != Stock && !(t == Scatter && noLineShows(at.node))
	marked := markerShows(at.node) && (t == Line || t == Scatter || t == Radar || t == Stock)
	if m := s.Marker; m != nil {
		marked = m.Symbol != "none" && m.Format == nil
	}
	if !drawn && !marked {
		return invalidSpec("the colour would show nowhere: this series has its format given, or no line, and no marker")
	}
	return nil
}

var pointOrder = []string{"idx", "invertIfNegative", "marker", "bubble3D", "explosion", "spPr", "pictureOptions", "extLst"}

// overPoints takes from the single points what would hide a change of their
// series.
func (e *Editor) overPoints(ser markup.Node, s SeriesSpec, t Type) {
	for p := range children(ser) {
		if !p.Is(nsC, "dPt") {
			continue
		}
		if circularType(t) && (s.Color.IsSet() || s.Format != nil) {
			e.put(p, pointOrder, "spPr")
		}
		if _, ok := s.Explosion.Get(); ok && circularType(t) {
			e.put(p, pointOrder, "explosion")
		}
		if v, ok := s.InvertIfNegative.Get(); ok && invertible(t) && !cc(p, "invertIfNegative").IsZero() {
			e.put(p, pointOrder, "invertIfNegative", boolTag("invertIfNegative", v))
		}
	}
}

// ResetSeriesFormat makes the colour, the line and fill and the marker of the
// i-th series automatic again, and of its single points: those of a new chart
// of this type. Whether lines and markers show at all follows the other series
// of the same type, and where there are none, stays as it is.
func (e *Editor) ResetSeriesFormat(i int) (err error) {
	defer e.keep(&err)
	at, err := e.at(i)
	if err != nil {
		return err
	}
	t, ser := typeOf(at.group), at.node
	w := e.writerFor(at, SeriesSpec{})
	var all, others []markup.Node
	for n := range children(at.group) {
		if n.Is(nsC, "ser") {
			all = append(all, n)
			if n != ser {
				others = append(others, n)
			}
		}
	}
	if len(others) == 0 {
		others = all
	}
	lines := slices.ContainsFunc(others, func(n markup.Node) bool { return !noLineShows(n) })
	markers := slices.ContainsFunc(others, markerShows)
	switch {
	case t == Line:
		w.s.Markers = markers
	case t == Radar && w.s.Style != StyleFilled && markers:
		w.s.Style = StyleMarker
	case t == Radar && w.s.Style != StyleFilled:
		w.s.Style = StyleStandard
	case t == Scatter && !lines:
		w.s.Style = StyleMarker
	case t == Scatter && !markers:
		w.s.Style = StyleLine
	case t == Scatter:
		w.s.Style = StyleLineMarker
	}
	if f := w.seriesFormat(0); f != "" {
		e.put(ser, serOrder, "spPr", f)
	} else {
		e.put(ser, serOrder, "spPr")
	}
	switch {
	case t == Stock && len(all) == 3 && all[2] == ser:
		// The close of a high-low-close chart is a dot.
		e.put(ser, serOrder, "marker", markerXML(&Marker{Symbol: "dot", Size: 7, Format: w.markerFormat(0)}))
	case t == Line && !w.s.ThreeD, t == Scatter, t == Radar && w.s.Style != StyleFilled, t == Stock:
		e.put(ser, serOrder, "marker", w.marker(0))
	default:
		e.put(ser, serOrder, "marker")
	}
	// A pie whose points differ in colour names each of them.
	count := 0
	if circularType(t) && w.vary() {
		for n := range cc(ser, "val").Descendants() {
			if n.Is(nsC, "ptCount") {
				count = integer(n.Parent(), "ptCount", 0, 0, maxColoredPoints)
				break
			}
		}
	}
	points := map[int]markup.Node{}
	var order []int
	for p := range children(ser) {
		if p.Is(nsC, "dPt") {
			e.put(p, pointOrder, "spPr")
			e.put(p, pointOrder, "marker")
			j := integer(p, "idx", 0, 0, maxPoints)
			if _, ok := points[j]; !ok {
				order = append(order, j)
			}
			points[j] = p
		}
	}
	if count == 0 {
		return nil
	}
	for j := range count {
		if _, ok := points[j]; !ok {
			order = append(order, j)
		}
	}
	slices.Sort(order)
	list := make([]string, len(order))
	for k, j := range order {
		format := pointFormat(j)
		if p, ok := points[j]; ok {
			if j < count {
				e.put(p, pointOrder, "spPr", spPrXML(format))
			}
			list[k] = string(p.XML())
		} else {
			list[k] = pointXML(&DataPoint{Index: j, Format: format}, t)
		}
	}
	e.put(ser, serOrder, "dPt", list...)
	return nil
}

func combines(t Type) bool {
	return t == Column || t == Line || t == Area || t == Scatter || t == Stock
}

// AddSeries adds a series. Without categories of its own it shares those of
// the first series. A Type or Secondary that no series has yet makes the chart
// a combination chart, with secondary axes where asked for.
func (e *Editor) AddSeries(s SeriesSpec) (err error) {
	defer e.keep(&err)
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
	if err := applies(&s, t); err != nil {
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
		w.s.Style = ChartStyle(val(host, "radarStyle"))
		w.s.ThreeD = strings.Contains(host.LocalName(), "3D")
		if t == Line {
			w.s.Markers = val(cc(cc(host, "ser"), "marker"), "symbol") != "none" && !cc(cc(host, "ser"), "marker").IsZero()
		}
	}
	if t == Scatter {
		w.s.Style = StyleLineMarker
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
