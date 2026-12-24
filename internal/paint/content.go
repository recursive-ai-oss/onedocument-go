package paint

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/vmlshape"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Objects is where the drawings of a part find what they refer to.
type Objects struct {
	// Part holds the drawings, whose relationships name pictures and charts.
	Part *opc.Part
	// Drawing resolves theme colours and styles.
	Drawing *drawing.Resolver
	// Charts gives the chart of a relationship of Part, nil when there is none.
	Charts ChartLookup
	// Package holds Part; without it diagrams are left out.
	Package *opc.Package
	// Other paints an object of a kind the painter has none for: n is the element in a:graphicData. It reports whether it did;
	// without it, or when it did not, the object is reported as skipped.
	Other func(p *Painter, n markup.Node, box layout.Rect) bool
	// Clip, when set, is what the objects show in, and TextArea what the text
	// of shapes does, which may reach past its shape.
	Clip, TextArea *layout.Rect
	// Scale is the percentage the text of shapes is set at, 0 for 100.
	Scale int
}

// Related returns the part a relationship of the part points at, nil when
// there is none.
func Related(part *opc.Part, id string) *opc.Part {
	if part == nil || id == "" {
		return nil
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok {
		return nil
	}
	return rels.Part(rel)
}

// ChartLookup gives the chart of a relationship of a part, nil when there is
// none.
type ChartLookup func(part *opc.Part, id string) *chart.Chart

// Charts indexes the charts of a package.
func Charts(pkg *opc.Package) ChartLookup {
	type key struct {
		part *opc.Part
		id   string
	}
	var byFrame map[key]*chart.Chart
	return func(part *opc.Part, id string) *chart.Chart {
		if byFrame == nil {
			byFrame = map[key]*chart.Chart{}
			// A chart that cannot be read is left out, as any damaged object.
			found, _ := chart.Find(pkg)
			for _, e := range found {
				byFrame[key{e.Host, e.RelationshipID}] = e.Chart
			}
		}
		return byFrame[key{part, id}]
	}
}

func child(n markup.Node, local string) markup.Node {
	for c := range n.Elements() {
		if c.LocalName() == local {
			return c
		}
	}
	return markup.Node{}
}

// relID is the r:embed, r:id or like attribute of an element.
func relID(n markup.Node, name string) string {
	for _, space := range []string{"http://schemas.openxmlformats.org/officeDocument/2006/relationships",
		"http://purl.oclc.org/ooxml/officeDocument/relationships"} {
		if v, ok := n.Attr(space, name); ok {
			return v
		}
	}
	return ""
}

// maxGroups bounds groups inside groups.
const maxGroups = 32

// Graphic paints the object of a wp:inline or wp:anchor element of a Word
// document in its box.
func (p *Painter) Graphic(o *Objects, frame markup.Node, box layout.Rect) {
	data := child(child(frame, "graphic"), "graphicData")
	if data.IsZero() {
		return
	}
	p.Figure(alternative(frame), func() {
		for c := range data.Elements() {
			p.object(o, c, box, placement{}, 0)
		}
	})
}

// placement is the turn and flips that the groups around an object give it.
type placement struct {
	rotation     int32
	flipH, flipV bool
}

func (p *Painter) object(o *Objects, n markup.Node, box layout.Rect, in placement, depth int) {
	if p.ctx.Err() != nil {
		return
	}
	if depth > maxGroups {
		p.Report(ContentSkipped)
		return
	}
	switch n.LocalName() {
	case "pic":
		// Inside a frame or group that has a description of its own, the
		// picture's is nested in it.
		p.Figure(alternative(n), func() { p.clippedTo(o.Clip, func() { p.drawingShape(o, n, box, in) }) })
	case "wsp", "sp", "cxnSp":
		var look drawing.Shape
		var placed Shape
		p.clippedTo(o.Clip, func() { look, placed = p.drawingShape(o, n, box, in) })
		if body := child(n, "txBody"); !body.IsZero() {
			p.shapeText(o, body, box, look, placed)
		}
	case "wgp", "grpSp":
		p.group(o, n, box, in, depth)
	case "chart":
		if o.Charts != nil {
			if c := o.Charts(o.Part, relID(n, "id")); c != nil {
				p.clippedTo(o.Clip, func() { p.Chart(box, c) })
				return
			}
		}
		p.Report(ContentSkipped)
	case "graphicFrame":
		for c := range child(child(n, "graphic"), "graphicData").Elements() {
			p.object(o, c, box, in, depth+1)
		}
	case "relIds":
		p.clippedTo(o.Clip, func() {
			if !p.smartArt(o, n, box) {
				p.Report(ContentSkipped)
			}
		})
	case "AlternateContent":
		// A choice that only newer programs read.
		for c := range office.Children(n.Parent()) {
			if c.Parent().Parent() == n {
				p.object(o, c, box, in, depth+1)
			}
		}
	case "cNvPr", "cNvGrpSpPr", "grpSpPr", "nvGrpSpPr", "extLst":
	default:
		p.clippedTo(o.Clip, func() {
			if o.Other == nil || !o.Other(p, n, box) {
				p.Report(ContentSkipped)
			}
		})
	}
}

func (p *Painter) drawingShape(o *Objects, n markup.Node, box layout.Rect, in placement) (drawing.Shape, Shape) {
	properties := child(n, "spPr")
	r := o.Drawing
	if r == nil {
		r = &drawing.Resolver{}
	}
	look := r.Shape(drawing.ShapeSource{Properties: properties, Style: child(n, "style")})
	s := Shape{Box: box, Geometry: look.Geometry, Fill: look.Fill, Line: look.Line, Effects: look.Effects,
		Colors: r.Colors(drawing.Color{}), Rotation: in.rotation, FlipH: in.flipH, FlipV: in.flipV}
	if look.HasTransform {
		t := look.Transform
		s.Rotation += int32(t.Rotation) % layout.FullTurn
		s.FlipH, s.FlipV = s.FlipH != t.FlipH, s.FlipV != t.FlipV
	}
	if s.Fill.Kind == drawing.PictureFill && s.Fill.Picture != nil {
		if part := Related(o.Part, s.Fill.Picture.Embed); part != nil {
			s.FillData, _ = part.Data()
		}
	}
	if blip := child(n, "blipFill"); !blip.IsZero() {
		s.Picture = p.BlipPicture(o.Part, drawing.ParseFill(blip).Resolve(s.Colors))
	}
	p.Shape(s)
	return look, s
}

// BlipPicture reads the picture a picture fill of a part names, and reports
// one that is not there.
func (p *Painter) BlipPicture(part *opc.Part, fill drawing.Fill) *Picture {
	if fill.Picture == nil {
		return nil
	}
	pic := PartPicture(Related(part, fill.Picture.Embed), fill.Picture)
	if pic == nil {
		p.Report(PictureMissing)
	}
	return pic
}

// group maps the children of a group from its child space to its box
// (ECMA-376 Part 1, 20.1.7.5).
func (p *Painter) group(o *Objects, n markup.Node, box layout.Rect, in placement, depth int) {
	t, ok := drawing.ParseTransform(child(child(n, "grpSpPr"), "xfrm"))
	if !ok {
		p.Report(ContentSkipped)
		return
	}
	// A group inside another carries its own turn and flips; the outer one's
	// are already in its box.
	turn := int32(t.Rotation) % layout.FullTurn
	own := placement{(in.rotation + turn) % layout.FullTurn, in.flipH != t.FlipH, in.flipV != t.FlipV}
	childX, childY := float64(t.ChildOffset.Value.X), float64(t.ChildOffset.Value.Y)
	kx, ky := 10.0, 10.0
	if t.ChildExtent.Value.CX > 0 {
		kx = float64(box.Width) / float64(t.ChildExtent.Value.CX)
	}
	if t.ChildExtent.Value.CY > 0 {
		ky = float64(box.Height) / float64(t.ChildExtent.Value.CY)
	}
	cx, cy := box.X+box.Width/2, box.Y+box.Height/2
	for c := range n.Elements() {
		var ct drawing.Transform
		var has bool
		switch c.LocalName() {
		case "pic", "wsp", "sp", "cxnSp":
			ct, has = drawing.ParseTransform(child(child(c, "spPr"), "xfrm"))
		case "grpSp":
			ct, has = drawing.ParseTransform(child(child(c, "grpSpPr"), "xfrm"))
		case "graphicFrame":
			ct, has = drawing.ParseTransform(child(c, "xfrm"))
		}
		if !has {
			continue
		}
		length := func(v float64) layout.Length {
			return layout.Length(max(-1e11, min(v, 1e11)))
		}
		inner := layout.Rect{
			X:      box.X + length((float64(ct.Offset.Value.X)-childX)*kx),
			Y:      box.Y + length((float64(ct.Offset.Value.Y)-childY)*ky),
			Width:  length(float64(ct.Extent.Value.CX) * kx),
			Height: length(float64(ct.Extent.Value.CY) * ky),
		}
		// The middle of the child moves with the group's flips and turn.
		x, y := inner.X+inner.Width/2, inner.Y+inner.Height/2
		if t.FlipH {
			x = 2*cx - x
		}
		if t.FlipV {
			y = 2*cy - y
		}
		x, y = layout.Turn{Angle: turn, X: cx, Y: cy}.Apply(x, y)
		inner.X, inner.Y = x-inner.Width/2, y-inner.Height/2
		p.object(o, c, inner, own, depth+1)
	}
}

// VML paints a shape of a legacy drawing (ECMA-376 Part 4, clause 19) in its
// box: its picture, or its plain outline and fill. Its text is not painted by
// this.
func (p *Painter) VML(o *Objects, shape markup.Node, box layout.Rect) {
	if shape.LocalName() == "group" {
		p.vmlGroup(o, shape, box, 0)
		return
	}
	if data := child(shape, "imagedata"); !data.IsZero() {
		var blip *drawing.BlipFill
		if c := vmlshape.Crop(data); c != [4]int{} {
			blip = &drawing.BlipFill{Source: drawing.Set(drawing.RelativeRect{Left: drawing.Percentage(c[0]), Top: drawing.Percentage(c[1]),
				Right: drawing.Percentage(c[2]), Bottom: drawing.Percentage(c[3])})}
		}
		if pic := PartPicture(Related(o.Part, relID(data, "id")), blip); pic != nil {
			p.Shape(Shape{Box: box, Picture: pic})
		} else {
			p.Report(PictureMissing)
		}
		return
	}
	attr := func(n markup.Node, name string) string {
		v, _ := n.Attr("", name)
		return v
	}
	off := func(v string) bool { return v == "f" || v == "false" }
	vmlColor := func(v, otherwise string) drawing.Color {
		v, _, _ = strings.Cut(v, " ")
		if named, ok := vmlColors[v]; ok {
			v = named
		}
		if c, ok := drawing.ParseRGB(strings.TrimPrefix(v, "#")); ok {
			return drawing.SRGB(c)
		}
		c, _ := drawing.ParseRGB(otherwise)
		return drawing.SRGB(c)
	}
	s := Shape{Box: box}
	if !off(attr(shape, "filled")) {
		s.Fill = drawing.Solid(vmlColor(attr(shape, "fillcolor"), "FFFFFF"))
	}
	if !off(attr(shape, "stroked")) {
		s.Line = drawing.Line{Width: drawing.Set(drawing.EMU(9525)), Fill: drawing.Solid(vmlColor(attr(shape, "strokecolor"), "000000"))}
	}
	if shape.LocalName() == "rect" || child(shape, "textbox") != (markup.Node{}) {
		p.Shape(s)
		return
	}
	p.Report(ContentSkipped)
}

// vmlGroup paints the pictures of a VML group, each in its place in the group's
// coordinates (ECMA-376 Part 4, 19.1.2.7). The other shapes are not painted.
func (p *Painter) vmlGroup(o *Objects, group markup.Node, box layout.Rect, depth int) {
	if depth >= 16 {
		p.Report(ContentSkipped)
		return
	}
	pair := func(name string, x, y float64) (float64, float64) {
		v, _ := group.Attr("", name)
		first, second, _ := strings.Cut(v, ",")
		if f, err := strconv.ParseFloat(strings.TrimSpace(first), 64); err == nil && math.Abs(f) < 1e12 {
			x = f
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(second), 64); err == nil && math.Abs(f) < 1e12 {
			y = f
		}
		return x, y
	}
	ox, oy := pair("coordorigin", 0, 0)
	cw, ch := pair("coordsize", 1000, 1000)
	if cw <= 0 || ch <= 0 {
		p.Report(ContentSkipped)
		return
	}
	for c := range group.Elements() {
		if c.LocalName() != "group" && child(c, "imagedata").IsZero() {
			if name := c.LocalName(); name != "shapetype" && child(c, "textbox").IsZero() {
				p.Report(ContentSkipped)
			}
			continue
		}
		var at [4]float64 // left, top, width, height
		style, _ := c.Attr("", "style")
		for property := range strings.SplitSeq(style, ";") {
			key, value, _ := strings.Cut(property, ":")
			v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if err != nil || !(math.Abs(v) < 1e12) {
				continue
			}
			switch strings.TrimSpace(key) {
			case "left", "margin-left":
				at[0] += v
			case "top", "margin-top":
				at[1] += v
			case "width":
				at[2] = v
			case "height":
				at[3] = v
			}
		}
		length := func(v float64) layout.Length { return layout.Length(max(-1e11, min(v, 1e11))) }
		kx, ky := float64(box.Width)/cw, float64(box.Height)/ch
		inner := layout.Rect{X: box.X + length(float64((at[0]-ox)*kx)), Y: box.Y + length(float64((at[1]-oy)*ky)),
			Width: length(float64(at[2] * kx)), Height: length(float64(at[3] * ky))}
		if c.LocalName() == "group" {
			p.vmlGroup(o, c, inner, depth+1)
		} else {
			p.VML(o, c, inner)
		}
	}
}

var vmlColors = map[string]string{"black": "000000", "white": "FFFFFF", "red": "FF0000", "green": "008000",
	"blue": "0000FF", "yellow": "FFFF00", "gray": "808080", "silver": "C0C0C0", "maroon": "800000", "navy": "000080",
	"purple": "800080", "teal": "008080", "lime": "00FF00", "aqua": "00FFFF", "fuchsia": "FF00FF", "olive": "808000"}

// Object paints one DrawingML object in a box: the inline or anchor of a Word
// drawing, a w:drawing, a graphic, or a shape, picture, group or frame.
func (p *Painter) Object(o *Objects, n markup.Node, box layout.Rect) {
	switch n.LocalName() {
	case "drawing":
		for c := range n.Elements() {
			p.Object(o, c, box)
		}
	case "inline", "anchor":
		p.Graphic(o, n, box)
	case "graphic", "graphicData":
		data := n
		if n.LocalName() == "graphic" {
			data = child(n, "graphicData")
		}
		for c := range data.Elements() {
			p.object(o, c, box, placement{}, 0)
		}
	default:
		p.object(o, n, box, placement{}, 0)
	}
}
