package presentation

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// Connection is what an end of a connector is attached to.
type Connection struct {
	// Shape is the id of the shape, 0 for an end that is attached to nothing.
	Shape uint32
	// Site is the index of the connection site of the shape's geometry.
	Site uint32
}

func (s *Shape) connectorProperties() markup.Node {
	return s.node.Child(nsP, "nvCxnSpPr").Child(nsP, "cNvCxnSpPr")
}

// Connections returns what the two ends of a connector are attached to; both
// are zero for other shapes.
func (s *Shape) Connections() (start, end Connection) {
	read := func(n markup.Node) Connection {
		return Connection{uint32(intAttr(n, "id", 0)), uint32(intAttr(n, "idx", 0))}
	}
	n := s.connectorProperties()
	return read(n.Child(nsA, "stCxn")), read(n.Child(nsA, "endCxn"))
}

// SetConnections attaches the ends of a connector to shapes of its surface, or
// detaches an end with the zero Connection. The connector does not move:
// PowerPoint routes it when one of the shapes is next moved.
func (s *Shape) SetConnections(start, end Connection) error {
	if err := s.surface.writable(); err != nil {
		return err
	}
	p := s.surface.p
	n := s.connectorProperties()
	if n.IsZero() {
		return p.invalid("pptx.not-a-connector", "the shape is not a connector")
	}
	var shapes []uint32
	for sh := range s.surface.AllShapes() {
		shapes = append(shapes, sh.ID())
	}
	for _, c := range []Connection{start, end} {
		if c.Shape != 0 && (c.Shape == s.ID() || !slices.Contains(shapes, c.Shape)) {
			return p.invalid("pptx.connection", "a connector attaches to another shape of its surface")
		}
	}
	for _, name := range []string{"stCxn", "endCxn"} {
		if old := n.Child(nsA, name); !old.IsZero() {
			if err := old.Remove(); err != nil {
				return err
			}
		}
	}
	// a:cxnSpLocks, a:stCxn, a:endCxn, a:extLst.
	for _, one := range []struct {
		name string
		c    Connection
	}{{"stCxn", start}, {"endCxn", end}} {
		if one.c.Shape == 0 {
			continue
		}
		xml := "<a:" + one.name + ` id="` + strconv.FormatUint(uint64(one.c.Shape), 10) + `" idx="` + strconv.FormatUint(uint64(one.c.Site), 10) + `"/>`
		var err error
		if ext := n.Child(nsA, "extLst"); !ext.IsZero() {
			_, err = p.insertBefore(ext, xml)
		} else {
			_, err = p.appendTo(n, xml)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// AddConnector adds a connector, such as "straightConnector1" or
// "bentConnector3", from one point to another, in front of the other shapes.
// See SetConnections to attach its ends to shapes.
func (s *surface) AddConnector(preset string, from, to drawing.Point) (*Shape, error) {
	box := Rect{min(from.X, to.X), min(from.Y, to.Y), max(from.X-to.X, to.X-from.X), max(from.Y-to.Y, to.Y-from.Y)}
	if err := s.checkBox(box); err != nil {
		return nil, err
	}
	if !isPreset(preset) {
		return nil, s.p.invalid("pptx.unknown-preset", "not a preset shape: "+preset)
	}
	flips := ""
	if to.X < from.X {
		flips += ` flipH="1"`
	}
	if to.Y < from.Y {
		flips += ` flipV="1"`
	}
	xfrm := strings.Replace(box.xfrm("a"), "<a:xfrm", "<a:xfrm"+flips, 1)
	id := s.nextShapeID()
	return s.addToTree("<p:cxnSp>" + nonVisualXML("CxnSp", id, "Connector", "", "") +
		"<p:spPr>" + xfrm + `<a:prstGeom prst="` + preset + `"><a:avLst/></a:prstGeom></p:spPr>` +
		`<p:style><a:lnRef idx="1"><a:schemeClr val="accent1"/></a:lnRef><a:fillRef idx="0"><a:schemeClr val="accent1"/></a:fillRef>` +
		`<a:effectRef idx="0"><a:schemeClr val="accent1"/></a:effectRef><a:fontRef idx="minor"><a:schemeClr val="tx1"/></a:fontRef></p:style></p:cxnSp>`)
}

// holder returns the node that stands for a shape among its siblings: the shape
// itself, or the alternate content around it.
func holder(n markup.Node) markup.Node {
	for up := n.Parent(); !up.IsZero() && !up.Is(nsP, "spTree") && !up.Is(nsP, "grpSp"); up = up.Parent() {
		if up.Is(nsMC, "AlternateContent") {
			n = up
		}
	}
	return n
}

// Group puts shapes of the surface that are side by side, not in different
// groups, into a new group, which takes the place of the frontmost of them. The
// shapes stay where they are on the slide. Placeholders cannot be grouped.
func (s *surface) Group(shapes ...*Shape) (*Shape, error) {
	if err := s.writable(); err != nil {
		return nil, err
	}
	invalid := func(msg string) (*Shape, error) { return nil, s.p.invalid("pptx.group", msg) }
	if len(shapes) == 0 {
		return invalid("there is nothing to group")
	}
	var nodes []markup.Node
	var parent markup.Node
	var x0, y0, x1, y1 drawing.EMU = math.MaxInt64, math.MaxInt64, math.MinInt64, math.MinInt64
	for _, sh := range shapes {
		if sh == nil || sh.surface != s {
			return invalid("the shapes must be of this surface")
		}
		n := holder(sh.node)
		if parent.IsZero() {
			parent = n.Parent()
		}
		if n.Parent() != parent || slices.Contains(nodes, n) {
			return invalid("the shapes must be side by side and each given once")
		}
		if !sh.ph().IsZero() {
			return invalid("a placeholder cannot be grouped")
		}
		t, ok := sh.ownTransform()
		if !ok || !t.Offset.Set || !t.Extent.Set {
			return invalid("a shape has no position and size")
		}
		nodes = append(nodes, n)
		o, e := t.Offset.Value, t.Extent.Value
		x0, y0 = min(x0, o.X), min(y0, o.Y)
		x1, y1 = max(x1, o.X+e.CX), max(y1, o.Y+e.CY)
	}
	// In the order they are drawn, whatever order they were given in.
	var ordered []markup.Node
	for c := range parent.Elements() {
		if slices.Contains(nodes, c) {
			ordered = append(ordered, c)
		}
	}
	id := s.nextShapeID()
	box := Rect{x0, y0, x1 - x0, y1 - y0}
	// The members keep their coordinates: the group's own space is the slide's.
	xfrm := fmt.Sprintf(`<a:xfrm><a:off x="%d" y="%d"/><a:ext cx="%d" cy="%d"/><a:chOff x="%[1]d" y="%[2]d"/><a:chExt cx="%[3]d" cy="%[4]d"/></a:xfrm>`,
		box.X, box.Y, box.Width, box.Height)
	front := ordered[len(ordered)-1]
	xml := "<p:grpSp>" + nonVisualXML("GrpSp", id, "Group", "", "") + "<p:grpSpPr>" + xfrm + "</p:grpSpPr></p:grpSp>"
	group, err := front.InsertXMLAfter(s.p.qualify(parent, xml))
	if err != nil {
		return nil, err
	}
	for _, n := range ordered {
		if err := group.AppendChild(n); err != nil {
			return nil, err
		}
	}
	return &Shape{group, s}, nil
}

// SlideBounds returns the box of the shape on its surface, through the offsets
// and scales of the groups around it, and false when nothing gives it a
// position. Rotations and flips are not applied: of a shape in a turned group
// it is the box before the group is turned.
func (s *Shape) SlideBounds() (Rect, bool) {
	t, ok := s.Transform()
	if !ok || !t.Offset.Set || !t.Extent.Set {
		return Rect{}, false
	}
	x, y := float64(t.Offset.Value.X), float64(t.Offset.Value.Y)
	w, h := float64(t.Extent.Value.CX), float64(t.Extent.Value.CY)
	for g := s.node.Parent(); !g.IsZero() && !g.Is(nsP, "spTree"); g = g.Parent() {
		if !g.Is(nsP, "grpSp") {
			continue
		}
		t, ok := drawing.ShapeProperties{Node: g.Child(nsP, "grpSpPr")}.Transform()
		if !ok || !t.Offset.Set || !t.Extent.Set || !t.ChildOffset.Set || !t.ChildExtent.Set {
			continue
		}
		scale := func(ext, child drawing.EMU) float64 {
			if child == 0 {
				return 1
			}
			return float64(ext) / float64(child)
		}
		sx, sy := scale(t.Extent.Value.CX, t.ChildExtent.Value.CX), scale(t.Extent.Value.CY, t.ChildExtent.Value.CY)
		x = float64(t.Offset.Value.X) + float64((x-float64(t.ChildOffset.Value.X))*sx)
		y = float64(t.Offset.Value.Y) + float64((y-float64(t.ChildOffset.Value.Y))*sy)
		w, h = float64(w*sx), float64(h*sy)
	}
	emu := func(v float64) drawing.EMU { return drawing.EMU(math.Round(max(-1e15, min(1e15, v)))) }
	return Rect{emu(x), emu(y), emu(w), emu(h)}, true
}
