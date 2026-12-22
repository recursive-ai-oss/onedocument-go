package presentation

import (
	"iter"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// consumer picks the branch of mc:AlternateContent that is read (ECMA-376 Part
// 3): the standard's own namespaces, Office's extensions and VML are
// understood.
var consumer = markup.Consumer{Understands: func(ns string) bool {
	return strings.HasPrefix(ns, "http://schemas.openxmlformats.org/") ||
		strings.HasPrefix(ns, "http://purl.oclc.org/ooxml/") ||
		strings.HasPrefix(ns, "http://schemas.microsoft.com/office/") ||
		ns == "urn:schemas-microsoft-com:vml"
}}

// ShapeKind says what a [Shape] is.
type ShapeKind uint8

// The kinds of shape.
const (
	// KindShape is p:sp: a preset or custom shape, a text box or a
	// placeholder.
	KindShape ShapeKind = iota + 1
	KindGroup
	KindPicture
	KindConnector
	// The following are graphic frames, told apart by what they hold.
	KindTable
	KindChart
	KindDiagram // SmartArt
	KindOLEObject
	KindGraphicFrame // any other graphic frame
	// KindContentPart is p:contentPart, such as ink.
	KindContentPart
)

var kindNames = [...]string{"", "shape", "group", "picture", "connector", "table", "chart", "diagram", "ole", "graphic-frame", "content-part"}

// String returns a lower-case name such as "picture".
func (k ShapeKind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return ""
}

// Shape is one shape of a slide, layout, master or notes page. It is a view of
// the markup; two values for the same shape have equal Nodes.
type Shape struct {
	node    markup.Node
	surface *surface
}

// Node returns the element of the shape.
func (s *Shape) Node() markup.Node { return s.node }

// Surface returns the slide, layout, master or notes page the shape is on.
func (s *Shape) Surface() Surface { return s.surface.self }

func isShape(n markup.Node) bool {
	if n.Name().Space != nsP {
		return false
	}
	switch n.LocalName() {
	case "sp", "grpSp", "pic", "cxnSp", "graphicFrame", "contentPart":
		return true
	}
	return false
}

func (s *surface) shapesIn(tree markup.Node) iter.Seq[*Shape] {
	return func(yield func(*Shape) bool) {
		if tree.IsZero() {
			return
		}
		// Collected first so that the caller may remove shapes while
		// iterating.
		var nodes []markup.Node
		for n := range consumer.Children(tree) {
			if isShape(n) {
				nodes = append(nodes, n)
			}
		}
		for _, n := range nodes {
			if !yield(&Shape{n, s}) {
				return
			}
		}
	}
}

func (s *surface) tree() markup.Node {
	return s.Node().Child(nsP, "cSld").Child(nsP, "spTree")
}

// Shapes iterates over the top-level shapes, back to front, which is also the
// reading order. Of an mc:AlternateContent block the branch that applies is
// read.
func (s *surface) Shapes() iter.Seq[*Shape] { return s.shapesIn(s.tree()) }

// AllShapes iterates over every shape, a group before its members.
func (s *surface) AllShapes() iter.Seq[*Shape] {
	return func(yield func(*Shape) bool) {
		var stack []*Shape
		push := func(seq iter.Seq[*Shape]) {
			mark := len(stack)
			for sh := range seq {
				stack = append(stack, sh)
			}
			for i, j := mark, len(stack)-1; i < j; i, j = i+1, j-1 {
				stack[i], stack[j] = stack[j], stack[i]
			}
		}
		push(s.Shapes())
		for len(stack) > 0 {
			sh := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !yield(sh) {
				return
			}
			push(sh.Shapes())
		}
	}
}

// Shapes iterates over the members of a group; it is empty for other shapes.
func (s *Shape) Shapes() iter.Seq[*Shape] {
	if s.Kind() != KindGroup {
		return func(func(*Shape) bool) {}
	}
	return s.surface.shapesIn(s.node)
}

// Kind returns what the shape is.
func (s *Shape) Kind() ShapeKind {
	switch s.node.LocalName() {
	case "sp":
		return KindShape
	case "grpSp":
		return KindGroup
	case "pic":
		return KindPicture
	case "cxnSp":
		return KindConnector
	case "contentPart":
		return KindContentPart
	}
	for n := range consumer.Children(s.graphicData()) {
		switch {
		case n.Is(nsA, "tbl"):
			return KindTable
		case n.Is(nsC, "chart") || n.LocalName() == "chart":
			return KindChart
		case n.Is(nsDgm, "relIds"):
			return KindDiagram
		case n.Is(nsP, "oleObj"):
			return KindOLEObject
		}
	}
	return KindGraphicFrame
}

func (s *Shape) graphicData() markup.Node {
	return s.node.Child(nsA, "graphic").Child(nsA, "graphicData")
}

// nonVisual returns the p:nvSpPr, p:nvPicPr or like element of the shape.
func (s *Shape) nonVisual() markup.Node {
	for n := range s.node.Elements() {
		if strings.HasPrefix(n.LocalName(), "nv") {
			return n
		}
	}
	return markup.Node{}
}

func (s *Shape) cNvPr() markup.Node { return s.nonVisual().Child(nsP, "cNvPr") }

// ID returns the identifier of the shape, unique on its surface.
func (s *Shape) ID() uint32 { return uint32(intAttr(s.cNvPr(), "id", 0)) }

// Name returns the name of the shape.
func (s *Shape) Name() string { return attr(s.cNvPr(), "name") }

// AltText returns the alternative text of the shape and its title.
func (s *Shape) AltText() (description, title string) {
	return attr(s.cNvPr(), "descr"), attr(s.cNvPr(), "title")
}

// Hidden reports whether the shape is not shown.
func (s *Shape) Hidden() bool { return boolAttr(s.cNvPr(), "hidden", false) }

// properties returns the p:spPr or p:grpSpPr of the shape.
func (s *Shape) properties() markup.Node {
	name := "spPr"
	if s.node.LocalName() == "grpSp" {
		name = "grpSpPr"
	}
	return s.node.Child(nsP, name)
}

// Properties returns a view of the visual properties the shape writes itself:
// transform, geometry, fill, line and effects. [Resolution.Shape] gives them
// with what is inherited. A graphic frame has none.
func (s *Shape) Properties() drawing.ShapeProperties {
	return drawing.ShapeProperties{Node: s.properties()}
}

// ownTransform returns the transform the shape writes itself.
func (s *Shape) ownTransform() (drawing.Transform, bool) {
	if s.node.LocalName() == "graphicFrame" {
		return drawing.ParseTransform(s.node.Child(nsP, "xfrm"))
	}
	return s.Properties().Transform()
}

// Transform returns the position, size, rotation and flips of the shape, its own
// or those of the placeholder it inherits them from. Inside a group they are in
// the coordinates of the group.
func (s *Shape) Transform() (drawing.Transform, bool) {
	for _, c := range s.Chain() {
		if t, ok := c.ownTransform(); ok {
			return t, true
		}
	}
	return drawing.Transform{}, false
}

// TextBody returns a view of the text the shape holds, for reading it as written
// and for changing its paragraphs and runs. Its Node is zero when the shape has
// no text body; [Shape.SetText] adds one.
func (s *Shape) TextBody() drawing.TextBody {
	return drawing.TextBody{Node: s.node.Child(nsP, "txBody")}
}

// Text returns the text of the shape, its paragraphs separated by line feeds and
// its line breaks as vertical tabs. For a group it is the text of the members,
// for a table that of the cells, with a tab between the cells of a row.
func (s *Shape) Text() string {
	var b textBuffer
	b.shape(s)
	return strings.TrimSuffix(string(b.text), "\n")
}
