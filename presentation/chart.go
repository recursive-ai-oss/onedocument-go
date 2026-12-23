package presentation

import (
	"cmp"
	"strconv"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/hostchart"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	chartURI = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsCX     = "http://schemas.microsoft.com/office/drawing/2014/chartex"
)

// Chart is a chart on a slide, layout or master. It stays valid until it is
// removed.
type Chart struct {
	shape *Shape
	part  *opc.Part
}

// AddChart adds a new chart in front of the other shapes, filling the box,
// with its data in a workbook embedded beside it, so that PowerPoint can edit
// it. The values are given as numbers and texts; see [chart.Spec], whose Width
// and Height the box replaces. A width or height of the box that is zero is
// taken from the Spec, or else is that of a chart Excel inserts: 5 inches by 3.
//
// It fails with [diag.ErrInvalid] for a Spec that describes no chart or has a
// reference to cells, and with [diag.ErrUnsupported] for the types of extended
// charts.
func (s *surface) AddChart(spec chart.Spec, box Rect) (*Chart, error) {
	if box.Width == 0 {
		box.Width = cmp.Or(spec.Width, 5*914400)
	}
	if box.Height == 0 {
		box.Height = cmp.Or(spec.Height, 3*914400)
	}
	if err := s.checkBox(box); err != nil {
		return nil, err
	}
	if s.tree().IsZero() {
		return nil, s.p.invalid("pptx.no-shape-tree", "the part has no shape tree")
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return nil, err
	}
	part, err := hostchart.Add(s.p.pkg, s.p.dir()+"/", spec)
	if err != nil {
		return nil, err
	}
	rel := rels.Add(s.p.relType(relBase+"chart"), part)
	c, r := chartURI, nsR
	if s.p.pkg.Strict() {
		c, r = strictBase+"drawingml/chart", s.p.namespace(nsR)
	}
	id := s.nextShapeID()
	name := spec.Name
	if name == "" {
		name = "Chart " + strconv.Itoa(int(id)-1)
	}
	shape, err := s.addToTree(`<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="` + strconv.Itoa(int(id)) + `" name="` + markup.Escape(name) +
		`" descr="` + markup.Escape(spec.Description) + `"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr>` + box.xfrm("p") +
		`<a:graphic><a:graphicData uri="` + c + `"><c:chart xmlns:c="` + c + `" xmlns:r="` + r + `" r:id="` + markup.Escape(rel.ID) + `"/>` +
		`</a:graphicData></a:graphic></p:graphicFrame>`)
	if err != nil {
		return nil, err
	}
	return &Chart{shape, part}, nil
}

// Chart returns the chart a shape shows.
func (s *Shape) Chart() (*Chart, bool) {
	data := s.graphicData()
	if data.IsZero() {
		return nil, false
	}
	for n := range data.Descendants() {
		if n.LocalName() != "chart" || !n.Is(chartURI, "chart") && !n.Is(nsCX, "chart") {
			continue
		}
		id, _ := n.Attr(nsR, "id")
		rels, err := s.surface.part.Relationships()
		if err != nil {
			return nil, false
		}
		if rel, ok := rels.ByID(id); ok {
			if part := rels.Part(rel); part != nil {
				return &Chart{s, part}, true
			}
		}
	}
	return nil, false
}

// Charts returns the charts of the surface, those in groups among them, in the
// order of its shapes.
func (s *surface) Charts() ([]*Chart, error) {
	if err := s.Load(); err != nil {
		return nil, err
	}
	var out []*Chart
	var queue []*Shape
	for sh := range s.Shapes() {
		queue = append(queue, sh)
	}
	for len(queue) > 0 {
		sh := queue[0]
		queue = queue[1:]
		if c, ok := sh.Chart(); ok {
			out = append(out, c)
		}
		var inner []*Shape
		for child := range sh.Shapes() {
			inner = append(inner, child)
		}
		queue = append(inner, queue...)
	}
	return out, nil
}

// Charts returns the charts of the slides, in the order of the slides and of
// their shapes. Those of layouts and masters are listed by their Charts.
func (p *Presentation) Charts() ([]*Chart, error) {
	var out []*Chart
	for slide := range p.Slides() {
		list, err := slide.Charts()
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	return out, nil
}

// Name is the name of the shape that shows the chart, such as "Chart 1".
func (c *Chart) Name() string { return c.shape.Name() }

// Shape is the shape that shows the chart, to move or name it.
func (c *Chart) Shape() *Shape { return c.shape }

// Part is the chart part.
func (c *Chart) Part() *opc.Part { return c.part }

func (c *Chart) alive() error {
	if c.shape == nil || c.shape.surface.p.pkg.Part(c.part.Name()) != c.part {
		return diag.NewError(diag.ErrInvalid, "pptx.chart", diag.Location{}, "the chart has been removed")
	}
	return c.shape.surface.writable()
}

// Read reads the chart as it now stands.
func (c *Chart) Read() (*chart.Chart, error) {
	if err := c.alive(); err != nil {
		return nil, err
	}
	return hostchart.Read(c.part, c.shape.surface.p.lim)
}

// Edit changes the chart through a [chart.Editor]. Values given to the editor
// are written into the embedded workbook as well as the chart. When f fails, or one
// of the editor's methods even if f ignores it, Edit returns the error and the
// presentation is left as it was.
func (c *Chart) Edit(f func(*chart.Editor) error) error {
	if err := c.alive(); err != nil {
		return err
	}
	return hostchart.Edit(c.part, c.shape.surface.p.lim, f)
}

// Remove takes the chart off its surface, with the parts only it used.
func (c *Chart) Remove() error {
	if err := c.alive(); err != nil {
		return err
	}
	return c.shape.Remove()
}
