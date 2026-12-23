package document

import (
	"strings"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/hostchart"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const nsChart = "http://schemas.openxmlformats.org/drawingml/2006/chart"

// The size of a new chart: 5 inches by 3, as Excel's.
const chartWidth, chartHeight = 4572000, 2743200

// Chart is a chart of a document. It stays valid until it is removed.
type Chart struct {
	d    *Document
	host *opc.Part // the story part that shows it
	part *opc.Part
	node markup.Node // the c:chart element of the drawing
}

// AddChart appends a run holding a new chart set in the line, with its data in
// a workbook embedded beside it, so that Word can edit it. The values are
// given as numbers and texts; see [chart.Spec].
//
// It fails with [diag.ErrInvalid] for a Spec that describes no chart or has a
// reference to cells, and with [diag.ErrUnsupported] for the types of extended
// charts.
func (p Paragraph) AddChart(spec chart.Spec) (*Chart, error) {
	x, err := p.d.index()
	if err != nil {
		return nil, err
	}
	if spec.Width < 0 || spec.Height < 0 {
		return nil, invalid("docx.chart", "a size is negative")
	}
	w, h := spec.Width, spec.Height
	if w == 0 {
		w = chartWidth
	}
	if h == 0 {
		h = chartHeight
	}
	rels, err := p.part.Relationships()
	if err != nil {
		return nil, err
	}
	// Ids are unique in the whole document.
	id := itoa(x.drawing + 1)
	name := spec.Name
	if name == "" {
		name = "Chart " + id
	}
	main := p.d.main.Name()
	part, err := hostchart.Add(p.d.pkg, main[:strings.LastIndexByte(main, '/')+1], spec)
	if err != nil {
		return nil, err
	}
	relType, wp, a, c, r := relBase+"chart", nsWP, nsA, nsChart, nsR
	if p.d.pkg.Strict() {
		relType = "http://purl.oclc.org/ooxml/officeDocument/relationships/chart"
		wp, a = "http://purl.oclc.org/ooxml/drawingml/wordprocessingDrawing", "http://purl.oclc.org/ooxml/drawingml/main"
		c, r = "http://purl.oclc.org/ooxml/drawingml/chart", "http://purl.oclc.org/ooxml/officeDocument/relationships"
	}
	rel := rels.Add(relType, part)
	inline := `<wp:inline xmlns:wp="` + wp + `" distT="0" distB="0" distL="0" distR="0"><wp:extent cx="` + itoa(int(w)) + `" cy="` + itoa(int(h)) + `"/>` +
		`<wp:docPr id="` + id + `" name="` + markup.Escape(name) + `" descr="` + markup.Escape(spec.Description) + `"/><wp:cNvGraphicFramePr/>` +
		`<a:graphic xmlns:a="` + a + `"><a:graphicData uri="` + c + `"><c:chart xmlns:c="` + c + `" xmlns:r="` + r + `" r:id="` + markup.Escape(rel.ID) + `"/>` +
		`</a:graphicData></a:graphic></wp:inline>`
	t := writer(p.node)
	n, err := p.node.AppendXML(t.el("r", t.el("drawing", inline)))
	if err != nil {
		return nil, err
	}
	for d := range n.Descendants() {
		if d.LocalName() == "chart" {
			return &Chart{d: p.d, host: p.part, part: part, node: d}, nil
		}
	}
	return nil, invalid("docx.chart", "the chart could not be added")
}

// Charts returns the charts of every story, in the order of [Document.Stories].
func (d *Document) Charts() ([]*Chart, error) {
	stories, err := d.Stories()
	if err != nil {
		return nil, err
	}
	var out []*Chart
	seen := map[*opc.Part]bool{}
	for _, s := range stories {
		if seen[s.part] {
			continue
		}
		seen[s.part] = true
		rels, err := s.part.Relationships()
		if err != nil {
			return nil, err
		}
		doc, err := d.parse(s.part)
		if err != nil {
			return nil, err
		}
		for n := range doc.Root().Descendants() {
			// Extended charts have a c:chart in the fallback or none; they
			// are listed by their relationship all the same.
			if n.LocalName() != "chart" || !n.Is(nsChart, "chart") && !n.Is("http://schemas.microsoft.com/office/drawing/2014/chartex", "chart") {
				continue
			}
			id, _ := n.Attr(nsR, "id")
			if rel, ok := rels.ByID(id); ok {
				if part := rels.Part(rel); part != nil {
					out = append(out, &Chart{d: d, host: s.part, part: part, node: n})
				}
			}
		}
	}
	return out, nil
}

// Part is the chart part.
func (c *Chart) Part() *opc.Part { return c.part }

// frame is the wp:inline or wp:anchor that holds the chart.
func (c *Chart) frame() markup.Node {
	for n := c.node.Parent(); !n.IsZero(); n = n.Parent() {
		if n.Is(nsWP, "inline") || n.Is(nsWP, "anchor") {
			return n
		}
	}
	return markup.Node{}
}

// Name is the name of the drawing that shows the chart.
func (c *Chart) Name() string {
	v, _ := c.frame().Child(nsWP, "docPr").Attr("", "name")
	return v
}

// Paragraph is the paragraph that holds the chart. It is the zero Paragraph
// for a chart that has been removed.
func (c *Chart) Paragraph() Paragraph {
	if c.alive() != nil {
		return Paragraph{}
	}
	for n := c.node.Parent(); !n.IsZero(); n = n.Parent() {
		if wName(n) == "p" {
			return Paragraph{c.d, c.host, n}
		}
	}
	return Paragraph{}
}

// Size is the size of the frame of the chart.
func (c *Chart) Size() (width, height drawing.EMU) {
	f, _ := drawing.ParseDocumentDrawing(c.frame())
	return f.Extent.CX, f.Extent.CY
}

// SetSize resizes the frame of the chart. It fails with [diag.ErrInvalid]
// unless both are positive.
func (c *Chart) SetSize(width, height drawing.EMU) error {
	if err := c.alive(); err != nil {
		return err
	}
	f, ok := drawing.ParseDocumentDrawing(c.frame())
	// ECMA-376 Part 1, 20.1.10.41: ST_PositiveCoordinate.
	if !ok || width <= 0 || height <= 0 || width > 27273042316900 || height > 27273042316900 {
		return invalid("docx.chart", "a chart takes a positive width and height")
	}
	f.Extent = drawing.Size{CX: width, CY: height}
	return drawing.SetDocumentDrawing(c.frame(), f)
}

func (c *Chart) alive() error {
	if c.d == nil || c.d.pkg.Part(c.part.Name()) != c.part {
		return invalid("docx.chart", "the chart has been removed")
	}
	return nil
}

// Read reads the chart as it now stands.
func (c *Chart) Read() (*chart.Chart, error) {
	if err := c.alive(); err != nil {
		return nil, err
	}
	return hostchart.Read(c.part, c.d.lim)
}

// Edit changes the chart through a [chart.Editor]. Values given to the editor
// are written into the embedded workbook as well as the chart. When f fails, or one
// of the editor's methods even if f ignores it, Edit returns the error and the
// document is left as it was.
func (c *Chart) Edit(f func(*chart.Editor) error) error {
	if err := c.alive(); err != nil {
		return err
	}
	return hostchart.Edit(c.part, c.d.lim, f)
}

// Remove takes the chart out of its paragraph, with the parts only it used.
func (c *Chart) Remove() error {
	if err := c.alive(); err != nil {
		return err
	}
	// The whole drawing goes, and with alternate content its other forms.
	var drop markup.Node
	for n := c.node.Parent(); !n.IsZero(); n = n.Parent() {
		if wName(n) == "drawing" || n.Is(markup.CompatibilityNamespace, "AlternateContent") {
			drop = n
		}
		if wName(n) == "r" {
			break
		}
	}
	if drop.IsZero() {
		return invalid("docx.chart", "the chart has been removed")
	}
	run := drop.Parent()
	var ids []string
	for n := range drop.Descendants() {
		if v, ok := n.Attr(nsR, "id"); ok {
			ids = append(ids, v)
		}
	}
	if err := drop.Remove(); err != nil {
		return err
	}
	// A run left with nothing but its formatting goes too.
	if wName(run) == "r" {
		empty := true
		for n := range run.Elements() {
			empty = empty && wName(n) == "rPr"
		}
		if empty {
			if err := run.Remove(); err != nil {
				return err
			}
		}
	}
	rels, err := c.host.Relationships()
	if err != nil {
		return err
	}
	doc, err := c.d.parse(c.host)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for n := range doc.Root().Descendants() {
		for a := range n.Attrs() {
			if a.Name.Space == nsR {
				used[a.Value] = true
			}
		}
	}
	var loose []*opc.Part
	for _, id := range ids {
		if rel, ok := rels.ByID(id); ok && !used[id] {
			loose = append(loose, rels.Part(rel))
			rels.Remove(id)
		}
	}
	hostchart.Sweep(c.d.pkg, loose...)
	return nil
}
