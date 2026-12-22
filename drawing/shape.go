package drawing

import (
	"slices"
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Transform is a two-dimensional transform, a:xfrm or p:xfrm. Flips apply
// before the rotation, about the centre of the box.
type Transform struct {
	Offset   Opt[Point]
	Extent   Opt[Size]
	Rotation Angle
	FlipH    bool
	FlipV    bool
	// ChildOffset and ChildExtent are the coordinates that the members of a
	// group use, which the group maps onto its own box.
	ChildOffset Opt[Point]
	ChildExtent Opt[Size]
}

// Point is a position.
type Point struct{ X, Y EMU }

// Size is a width and a height.
type Size struct{ CX, CY EMU }

// ParseTransform reads a transform element. It reports false for the zero
// node.
func ParseTransform(n markup.Node) (Transform, bool) {
	if n.IsZero() {
		return Transform{}, false
	}
	t := Transform{Rotation: angleAttr(n, "rot").Value, FlipH: boolAttr(n, "flipH").Value, FlipV: boolAttr(n, "flipV").Value}
	point := func(name string) Opt[Point] {
		c := dml(n, name)
		return Opt[Point]{Point{emuAttr(c, "x").Value, emuAttr(c, "y").Value}, !c.IsZero()}
	}
	size := func(name string) Opt[Size] {
		c := dml(n, name)
		return Opt[Size]{Size{emuAttr(c, "cx").Value, emuAttr(c, "cy").Value}, !c.IsZero()}
	}
	t.Offset, t.Extent, t.ChildOffset, t.ChildExtent = point("off"), size("ext"), point("chOff"), size("chExt")
	return t, true
}

func (t Transform) attrs() []string {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return ""
	}
	return []string{"rot", unless(t.Rotation, 0), "flipH", flag(t.FlipH), "flipV", flag(t.FlipV)}
}

var transformSlots = slots{"off", "ext", "chOff", "chExt"}

// SetTransform writes t to a transform element, keeping what else is there.
// Unset members are removed.
func SetTransform(n markup.Node, t Transform) error {
	if n.IsZero() {
		return errNoNode
	}
	was, _ := ParseTransform(n)
	if err := setChanged(n, was.attrs(), t.attrs()); err != nil {
		return err
	}
	set := func(i int, present bool, names [2]string, a, b EMU) error {
		if !present {
			return transformSlots.replace(n, i, "")
		}
		c, err := transformSlots.ensure(n, i, transformSlots[i])
		if err != nil {
			return err
		}
		return setAttrs(c, names[0], itoa(a), names[1], itoa(b))
	}
	xy, wh := [2]string{"x", "y"}, [2]string{"cx", "cy"}
	for _, err := range []error{
		set(0, t.Offset.Set, xy, t.Offset.Value.X, t.Offset.Value.Y),
		set(1, t.Extent.Set, wh, t.Extent.Value.CX, t.Extent.Value.CY),
		set(2, t.ChildOffset.Set, xy, t.ChildOffset.Value.X, t.ChildOffset.Value.Y),
		set(3, t.ChildExtent.Set, wh, t.ChildExtent.Value.CX, t.ChildExtent.Value.CY),
	} {
		if err != nil {
			return err
		}
	}
	return nil
}

// Guide is a named formula, a:gd. In an adjust value list it overrides a value
// of a preset shape.
type Guide struct{ Name, Formula string }

// maxGuides bounds the guides read from one list.
const maxGuides = 4096

// ShapeProperties is a view of the visual properties of a shape, picture or
// group: p:spPr, wps:spPr, xdr:spPr, pic:spPr, dsp:spPr, c:spPr, p:grpSpPr
// and their like.
type ShapeProperties struct{ Node markup.Node }

var shapeSlots = slots{"xfrm", "custGeom prstGeom", fillNames, "ln", "effectLst effectDag", "scene3d", "sp3d"}

const (
	slotTransform = iota
	slotGeometry
	slotFill
	slotLine
	slotEffects
	slotScene
	slotShape3D
)

// Transform returns a:xfrm; false when there is none.
func (s ShapeProperties) Transform() (Transform, bool) { return ParseTransform(dml(s.Node, "xfrm")) }

// SetTransform writes a:xfrm.
func (s ShapeProperties) SetTransform(t Transform) error {
	if s.Node.IsZero() {
		return errNoNode
	}
	x, err := shapeSlots.ensure(s.Node, slotTransform, "xfrm")
	if err != nil {
		return err
	}
	return SetTransform(x, t)
}

// Fill returns the fill written here.
func (s ShapeProperties) Fill() Fill { return fillIn(s.Node) }

// SetFill replaces the fill; an unset fill removes it. A picture fill that
// takes the place of one is written into it, as [SetBlipFill] does, so that
// its effects stay unless f says otherwise.
func (s ShapeProperties) SetFill(f Fill) error {
	if !s.Node.IsZero() && f.XML() == s.Fill().XML() {
		return nil
	}
	if old := dml(s.Node, "blipFill"); f.Kind == PictureFill && !old.IsZero() {
		return SetBlipFill(old, *f.picture())
	}
	return shapeSlots.replace(s.Node, slotFill, f.XML())
}

// Line returns a:ln; false when there is none.
func (s ShapeProperties) Line() (Line, bool) {
	ln := dml(s.Node, "ln")
	return ParseLine(ln), !ln.IsZero()
}

// SetLine replaces a:ln, and removes it for the zero Line. When the line
// changes, extensions inside the old element go with it.
func (s ShapeProperties) SetLine(l Line) error {
	frag := ""
	if !l.isZero() {
		frag = l.XML()
	}
	if old, ok := s.Line(); ok && frag != "" && old.XML() == frag {
		return nil
	}
	return shapeSlots.replace(s.Node, slotLine, frag)
}

// Effects returns a:effectLst.
func (s ShapeProperties) Effects() Effects { return effectsIn(s.Node) }

// SetEffects replaces a:effectLst, or an a:effectDag; unset effects remove it.
func (s ShapeProperties) SetEffects(e Effects) error {
	if !s.Node.IsZero() && e.Set && e.XML() == s.Effects().XML() {
		return nil
	}
	return shapeSlots.replace(s.Node, slotEffects, e.XML())
}

// PresetGeometry returns the name of the preset shape and the adjust values
// written for it. It reports false when there is no a:prstGeom.
func (s ShapeProperties) PresetGeometry() (name string, adjust []Guide, ok bool) {
	g := dml(s.Node, "prstGeom")
	if g.IsZero() {
		return "", nil, false
	}
	return attr(g, "prst"), adjustValues(g), true
}

// SetPresetGeometry replaces the geometry with a preset shape. The preset and
// every adjust name must be known (see [AdjustNames]): PowerPoint does not
// open a file with others.
func (s ShapeProperties) SetPresetGeometry(name string, adjust []Guide) error {
	names, ok := AdjustNames(name)
	if !ok {
		return diag.NewError(diag.ErrInvalid, "drawing.unknown-preset", diag.Location{}, "no preset shape is named "+strconv.Quote(name))
	}
	for _, a := range adjust {
		if !slices.Contains(names, a.Name) {
			return diag.NewError(diag.ErrInvalid, "drawing.unknown-adjust", diag.Location{},
				name+" has no adjust value named "+strconv.Quote(a.Name))
		}
	}
	if old, had, ok := s.PresetGeometry(); ok && old == name && slices.Equal(had, adjust) {
		return nil
	}
	var w xw
	w.start("prstGeom", "prst", name)
	w.start("avLst")
	for _, g := range adjust {
		w.leaf("gd", "name", g.Name, "fmla", g.Formula)
	}
	w.end()
	w.end()
	return shapeSlots.replace(s.Node, slotGeometry, w.String())
}

// Geometry returns the a:prstGeom or a:custGeom element, or the zero node.
func (s ShapeProperties) Geometry() markup.Node {
	if g := dml(s.Node, "prstGeom"); !g.IsZero() {
		return g
	}
	return dml(s.Node, "custGeom")
}

// StyleReference is a reference to a theme style and the colour it gives the
// style's phClr.
type StyleReference struct {
	Index int
	Color Color
}

// FontReference is a:fontRef: which theme fonts and what colour the text of a
// shape has unless its own properties say otherwise.
type FontReference struct {
	Index string // "major", "minor", "none" or "" when there is no reference
	Color Color
}

// TextStyle returns the reference as the weakest entry of a chain of text
// styles.
func (f FontReference) TextStyle() ListStyle {
	var p ParagraphProperties
	if f.Color.IsSet() {
		p.DefaultRun.Fill = Solid(f.Color)
	}
	if code := map[string]string{"major": "+mj-", "minor": "+mn-"}[f.Index]; code != "" {
		p.DefaultRun.Latin = Some(TextFont{Typeface: code + "lt"})
		p.DefaultRun.EastAsian = Some(TextFont{Typeface: code + "ea"})
		p.DefaultRun.ComplexScript = Some(TextFont{Typeface: code + "cs"})
	}
	return ListStyle{Default: p}
}

// ShapeStyle is the theme style references of a shape: p:style, wps:style,
// xdr:style or dsp:style.
type ShapeStyle struct {
	Line, Fill, Effect Opt[StyleReference]
	Font               FontReference
}

// ParseShapeStyle reads a shape style element; the zero node gives the zero
// ShapeStyle.
func ParseShapeStyle(n markup.Node) ShapeStyle {
	ref := func(name string) Opt[StyleReference] {
		r := dml(n, name)
		return Opt[StyleReference]{StyleReference{intAttr(r, "idx").Value, colorIn(r)}, !r.IsZero()}
	}
	f := dml(n, "fontRef")
	return ShapeStyle{ref("lnRef"), ref("fillRef"), ref("effectRef"), FontReference{attr(f, "idx"), colorIn(f)}}
}

// Resolver resolves what a shape or its text says against a theme.
type Resolver struct {
	Theme *ThemeStyles
	// Map is the colour map; nil is [DefaultColorMap].
	Map *ColorMap
	// Script is the ISO 15924 writing system for theme fonts that depend on
	// it.
	Script string
	// System gives the value of system colours; see [ColorContext].
	System func(name string) (RGB, bool)
}

// Colors returns the context for resolving a colour, with placeholder as what
// phClr stands for.
func (r *Resolver) Colors(placeholder Color) ColorContext {
	ctx := ColorContext{Map: r.Map, Placeholder: placeholder, System: r.System}
	if r.Theme != nil {
		ctx.Scheme = &r.Theme.Colors
	}
	return ctx
}

func (r *Resolver) format() *FormatScheme {
	if r.Theme == nil {
		return &FormatScheme{}
	}
	return &r.Theme.Format
}

// StyleFill resolves a fill reference, as a:fillRef or p:bgRef make them.
func (r *Resolver) StyleFill(ref StyleReference) Fill {
	return r.format().Fill(ref.Index).Resolve(r.Colors(ref.Color))
}

// ShapeSource is one place a shape takes its appearance from: the shape
// itself, or a placeholder it inherits from.
type ShapeSource struct {
	Properties markup.Node // spPr, or the zero node
	Style      markup.Node // style, or the zero node
}

// Shape is the appearance of a shape with inheritance and theme styles applied
// and every colour absolute.
type Shape struct {
	Transform    Transform
	HasTransform bool
	// Geometry is the a:prstGeom or a:custGeom in force, or the zero node.
	Geometry markup.Node
	// Fill is GroupFill when the shape takes the fill of its group, which the
	// caller substitutes.
	Fill    Fill
	Line    Line
	Effects Effects
	Font    FontReference
	// Scene and ThreeD are the a:scene3d and a:sp3d in force, their colours
	// absolute.
	Scene  Opt[Scene3D]
	ThreeD Opt[Shape3D]
}

// Shape resolves a shape from its sources, nearest first: the shape, then the
// placeholders it inherits from. Each property is taken from the first source
// that gives it, either in its properties or through its style; what a source
// writes itself wins over its style reference. A reference to fill 0 or 1000,
// or to line 0, names no style, so it sets nothing. A line is merged attribute
// by attribute. What no source gives stays unset.
func (r *Resolver) Shape(sources ...ShapeSource) Shape {
	var out Shape
	ctx := r.Colors(Color{})
	for _, src := range sources {
		props := ShapeProperties{src.Properties}
		style := ParseShapeStyle(src.Style)
		if !out.HasTransform {
			out.Transform, out.HasTransform = props.Transform()
		}
		if out.Geometry.IsZero() {
			out.Geometry = props.Geometry()
		}
		if out.Fill.Kind == FillUnset {
			if f := props.Fill(); f.Kind != FillUnset {
				out.Fill = f.Resolve(ctx)
			} else if i := style.Fill.Value.Index; style.Fill.Set && i != 0 && i != 1000 {
				out.Fill = r.StyleFill(style.Fill.Value)
			}
		}
		if ln, ok := props.Line(); ok {
			out.Line = out.Line.Inherit(ln.Resolve(ctx))
		}
		if style.Line.Set && style.Line.Value.Index != 0 {
			ref := style.Line.Value
			out.Line = out.Line.Inherit(r.format().Line(ref.Index).Resolve(r.Colors(ref.Color)))
		}
		if !out.Effects.Set {
			if e := props.Effects(); e.Set {
				out.Effects = e.Resolve(ctx)
			} else if style.Effect.Set {
				ref := style.Effect.Value
				out.Effects = r.format().Effect(ref.Index).Resolve(r.Colors(ref.Color))
			}
		}
		// The theme's effect style may carry a scene and a shape of its own.
		var themeScene Opt[Scene3D]
		var theme3D Opt[Shape3D]
		var themeColor Color
		if i := style.Effect.Value.Index - 1; style.Effect.Set && i >= 0 {
			themeColor = style.Effect.Value.Color
			if f := r.format(); i < len(f.Scenes) && i < len(f.Shapes3D) {
				themeScene, theme3D = f.Scenes[i], f.Shapes3D[i]
			}
		}
		if !out.Scene.Set {
			if v, ok := props.Scene3D(); ok {
				out.Scene = Some(v)
			} else {
				out.Scene = themeScene
			}
		}
		if !out.ThreeD.Set {
			if v, ok := props.Shape3D(); ok {
				out.ThreeD = Some(v.Resolve(ctx))
			} else if theme3D.Set {
				out.ThreeD = Some(theme3D.Value.Resolve(r.Colors(themeColor)))
			}
		}
		if out.Font.Index == "" && !out.Font.Color.IsSet() {
			out.Font = FontReference{style.Font.Index, style.Font.Color.Absolute(ctx)}
		}
	}
	return out
}
