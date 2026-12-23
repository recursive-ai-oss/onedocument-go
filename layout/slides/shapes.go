package slides

import (
	"math"
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/dmlmath"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/smartart"
)

// Object is the Source of the blocks of a shape: the shape as it looks on the
// slide, with what it inherits applied. Its block comes before the block of its
// text.
type Object struct {
	// Shape is the shape on the slide, its layout or its master.
	Shape *presentation.Shape
	Slide *presentation.Slide
	// Look is the appearance of the shape, colours absolute.
	Look drawing.Shape
	// Box is where the shape is before it is turned about its centre, with the
	// height that fitting its text gave it (see [WithAutofit]).
	Box layout.Rect
	// Rotation is clockwise, in 60000ths of a degree, and comes after the flips.
	// Both include those of the groups around the shape.
	Rotation     int32
	FlipH, FlipV bool
	// Diagram says how the shapes of a SmartArt diagram were made; nil for a
	// shape that is none, or a diagram that could not be read.
	Diagram *smartart.Result
}

// Cell is the Source of the blocks of a table cell. Its fill and borders come
// in one block, its text in another.
type Cell struct {
	Table       *Object
	Cell        *presentation.Cell
	Row, Column int
	Style       drawing.CellStyle
	// Box is the cell with those it covers.
	Box layout.Rect
}

// maxLength bounds any measure taken from a file, some 5,000 inches.
const maxLength = 5000 * 72 * layout.Point

func emu(v drawing.EMU) layout.Length {
	return layout.Length(max(-int64(maxLength)/10, min(int64(v), int64(maxLength)/10))) * 10
}

func (b *builder) firstNumber() int {
	if v, ok := b.p.Node().Attr("", "firstSlideNum"); ok {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil {
			return int(n)
		}
	}
	return 1
}

// slide draws the background, the shapes of the master and layout that are not
// placeholders, and then the slide's own.
func (b *builder) slide(page *layout.Canvas, s *presentation.Slide, number int) error {
	res := b.resolved.Resolve(s)
	b.res, b.current, b.number = res, s, number
	b.colors = res.Drawing().Colors(drawing.Color{})
	if fill, _ := res.Background(); fill.Kind == drawing.SolidFill {
		if color := b.hex(fill.Color); color != "" {
			page.Blocks = append(page.Blocks, &layout.Block{Source: s, Fills: []layout.Fill{
				{Rect: layout.Rect{Width: page.Width, Height: page.Height}, Color: color}}})
		}
	}
	if l := s.Layout(); l != nil {
		if m := l.Master(); m != nil && s.ShowsMasterShapes() && l.ShowsMasterShapes() {
			for shape := range m.Shapes() {
				if err := b.shape(page, shape, true); err != nil {
					return err
				}
			}
		}
		if s.ShowsMasterShapes() {
			for shape := range l.Shapes() {
				if err := b.shape(page, shape, true); err != nil {
					return err
				}
			}
		}
	}
	for shape := range s.Shapes() {
		if err := b.shape(page, shape, false); err != nil {
			return err
		}
	}
	return nil
}

// shape draws one shape; inherited ones are those of the layout and master,
// whose placeholders only say where the slide's go.
func (b *builder) shape(page *layout.Canvas, s *presentation.Shape, inherited bool) error {
	if err := b.ctx.Err(); err != nil {
		return err
	}
	if s.Hidden() {
		return nil
	}
	if _, ok := s.Placeholder(); ok && inherited {
		return nil
	}
	// Groups are no deeper than the XML they are written in, which the parser
	// bounds.
	if s.Kind() == presentation.KindGroup {
		b.groups = append(b.groups, s)
		defer func() { b.groups = b.groups[:len(b.groups)-1] }()
		for member := range s.Shapes() {
			if err := b.shape(page, member, inherited); err != nil {
				return err
			}
		}
		return nil
	}
	obj := b.object(s)
	page.Blocks = append(page.Blocks, &layout.Block{Source: obj})
	switch s.Kind() {
	case presentation.KindTable:
		return b.table(page, obj)
	case presentation.KindChart:
		b.note("layout.chart")
	case presentation.KindDiagram:
		return b.diagram(page, obj)
	case presentation.KindOLEObject, presentation.KindGraphicFrame, presentation.KindContentPart:
		b.note("layout.object")
	}
	text, ok := b.res.Text(s)
	if !ok {
		return nil
	}
	return b.shapeText(page, obj, text)
}

// object places a shape on the slide, through the groups it is in (ECMA-376
// Part 1, 20.1.7.6).
func (b *builder) object(s *presentation.Shape) *Object {
	obj := &Object{Shape: s, Slide: b.current, Look: b.res.Shape(s)}
	if r, ok := s.SlideBounds(); ok {
		obj.Box = layout.Rect{X: emu(r.X), Y: emu(r.Y), Width: max(0, emu(r.Width)), Height: max(0, emu(r.Height))}
	} else if t := obj.Look.Transform; obj.Look.HasTransform && t.Offset.Set && t.Extent.Set {
		obj.Box = layout.Rect{X: emu(t.Offset.Value.X), Y: emu(t.Offset.Value.Y),
			Width: max(0, emu(t.Extent.Value.CX)), Height: max(0, emu(t.Extent.Value.CY))}
	}
	if t := obj.Look.Transform; obj.Look.HasTransform {
		obj.Rotation, obj.FlipH, obj.FlipV = int32(t.Rotation)%layout.FullTurn, t.FlipH, t.FlipV
	}
	// The flips and turns of the groups apply from the innermost out.
	for i := len(b.groups) - 1; i >= 0; i-- {
		g := b.groups[i]
		t, ok := g.Transform()
		r, bounded := g.SlideBounds()
		if !ok || !bounded || !t.FlipH && !t.FlipV && t.Rotation == 0 {
			continue
		}
		cx, cy := emu(r.X)+emu(r.Width)/2, emu(r.Y)+emu(r.Height)/2
		x, y := obj.Box.X+obj.Box.Width/2, obj.Box.Y+obj.Box.Height/2
		if t.FlipH {
			x, obj.Rotation, obj.FlipH = 2*cx-x, -obj.Rotation, !obj.FlipH
		}
		if t.FlipV {
			y, obj.Rotation, obj.FlipV = 2*cy-y, -obj.Rotation, !obj.FlipV
		}
		turn := int32(t.Rotation) % layout.FullTurn
		x, y = layout.Turn{Angle: turn, X: cx, Y: cy}.Apply(x, y)
		obj.Box.X, obj.Box.Y = x-obj.Box.Width/2, y-obj.Box.Height/2
		obj.Rotation = (obj.Rotation + turn) % layout.FullTurn
	}
	return obj
}

// textArea is the part of a shape's box that its geometry leaves to text.
func (b *builder) textArea(obj *Object) layout.Rect {
	box := obj.Box
	if obj.Look.Geometry.IsZero() || box.Width <= 0 || box.Height <= 0 {
		return box
	}
	g, adjust, err := drawing.GeometryOf(obj.Look.Geometry, diag.Limits{})
	if err != nil || g == nil {
		return box
	}
	r := g.Evaluate(drawing.EMU(box.Width/10), drawing.EMU(box.Height/10), adjust).TextRect
	at := func(v float64) layout.Length {
		if !(v > -float64(maxLength/10) && v < float64(maxLength/10)) {
			return 0
		}
		return layout.Length(math.Round(v)) * 10
	}
	out := layout.Rect{X: box.X + at(r.Left), Y: box.Y + at(r.Top), Width: at(r.Right) - at(r.Left), Height: at(r.Bottom) - at(r.Top)}
	if out.Width <= 0 || out.Height <= 0 {
		return box
	}
	return out
}

func (b *builder) shapeText(page *layout.Canvas, obj *Object, text presentation.Text) error {
	if isEmpty(text) {
		return nil
	}
	props := text.Body
	turn := int32(props.Rotation.Value) % layout.FullTurn
	if !props.Upright.Value {
		turn = (turn + obj.Rotation) % layout.FullTurn
		if obj.FlipV {
			turn = (turn + layout.FullTurn/2) % layout.FullTurn
		}
	}
	if err := b.autofit(obj, &text, turned(props)); err != nil {
		return err
	}
	// The box may have changed.
	inner := inset(b.textArea(obj), props)
	block := &layout.Block{Source: obj}
	lines, fills, err := b.body(text, inner, block)
	if err != nil {
		return err
	}
	block.Lines, block.Fills = lines, fills
	if turn != 0 {
		block.Turns = append(block.Turns, layout.Turn{Angle: turn, X: obj.Box.X + obj.Box.Width/2, Y: obj.Box.Y + obj.Box.Height/2})
	}
	page.Blocks = append(page.Blocks, block)
	return nil
}

func inset(r layout.Rect, p drawing.BodyProperties) layout.Rect {
	left, top := emu(p.InsetLeft.Value), emu(p.InsetTop.Value)
	return layout.Rect{X: r.X + left, Y: r.Y + top,
		Width: r.Width - left - emu(p.InsetRight.Value), Height: r.Height - top - emu(p.InsetBottom.Value)}
}

func isEmpty(t presentation.Text) bool {
	for _, p := range t.Paragraphs {
		if math := dmlmath.Read(p.Node); !math.Empty() {
			return false
		}
		for _, r := range p.Runs {
			if r.Text != "" {
				return false
			}
		}
	}
	return true
}

func attr(n markup.Node, name string) string {
	v, _ := n.Attr("", name)
	return v
}
