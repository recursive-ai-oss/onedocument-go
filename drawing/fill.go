package drawing

import (
	"slices"

	"recursiveai.org/go/onedocument/markup"
)

// FillKind says what a [Fill] paints with.
type FillKind uint8

// The fills, ECMA-376 Part 1, 20.1.8.
const (
	// FillUnset is the zero Fill: none is written, so one is inherited.
	FillUnset FillKind = iota
	NoFill
	SolidFill
	GradientFill
	PictureFill
	PatternFill
	// GroupFill takes the fill of the group that holds the shape.
	GroupFill
)

const fillNames = "noFill solidFill gradFill blipFill pattFill grpFill"

var fillElements = []string{"", "noFill", "solidFill", "gradFill", "blipFill", "pattFill", "grpFill"}

// Fill is the fill of a shape, a line or text. Only the field that Kind names
// is used.
type Fill struct {
	Kind     FillKind
	Color    Color // SolidFill
	Gradient *Gradient
	Pattern  *Pattern
	Picture  *BlipFill
}

// Solid returns a solid fill.
func Solid(c Color) Fill { return Fill{Kind: SolidFill, Color: c} }

// GradientStop is a colour at a position along a gradient.
type GradientStop struct {
	Position Percentage
	Color    Color
}

// RelativeRect is a rectangle given by how far each edge is inside the edge it
// is relative to; negative values lie outside.
type RelativeRect struct{ Left, Top, Right, Bottom Percentage }

// Gradient is a gradient fill.
type Gradient struct {
	Stops []GradientStop // in the order written
	// Linear is set for a:lin, with its angle and whether the angle scales
	// with the shape.
	Linear bool
	Angle  Angle
	Scaled Opt[bool]
	// Path is "shape", "circle" or "rect" for a:path, else "".
	Path     string
	FillTo   Opt[RelativeRect] // a:fillToRect
	TileRect Opt[RelativeRect]
	Flip     string // "none", "x", "y", "xy" or ""
	Rotate   Opt[bool]
}

// Pattern is a preset pattern in two colours.
type Pattern struct {
	Preset                 string // ST_PresetPatternVal, such as "dkHorz"
	Foreground, Background Color
}

// BlipFill is a picture used as a fill.
type BlipFill struct {
	// Embed and Link are relationship ids of the part that holds the fill; a
	// linked picture is never fetched.
	Embed, Link string
	// FromTheme is set on a fill taken from the theme's styles, whose ids are
	// relationships of the theme part.
	FromTheme bool
	Source    Opt[RelativeRect] // a:srcRect, the crop
	// Stretch is the a:fillRect of a:stretch; unset when the picture is not
	// stretched.
	Stretch Opt[RelativeRect]
	Tile    *Tile
	Rotate  Opt[bool]
	DPI     Opt[int]
	// Effects are the changes made to the picture, in order. A picture that
	// was read has a list that is not nil; writing nil keeps the effects of
	// the element written to.
	Effects []BlipEffect
}

// Tile repeats a picture across a shape.
type Tile struct {
	OffsetX, OffsetY EMU
	ScaleX, ScaleY   Percentage
	Flip, Align      string
}

func relativeRect(n markup.Node) Opt[RelativeRect] {
	if n.IsZero() {
		return Opt[RelativeRect]{}
	}
	return Some(RelativeRect{pctAttr(n, "l").Value, pctAttr(n, "t").Value, pctAttr(n, "r").Value, pctAttr(n, "b").Value})
}

func (w *xw) relativeRect(name string, r Opt[RelativeRect]) {
	if !r.Set {
		return
	}
	nz := func(p Percentage) string {
		if p == 0 {
			return ""
		}
		return itoa(p)
	}
	w.leaf(name, "l", nz(r.Value.Left), "t", nz(r.Value.Top), "r", nz(r.Value.Right), "b", nz(r.Value.Bottom))
}

// maxGradientStops bounds the stops read from one gradient.
const maxGradientStops = 1000

// ParseFill reads a fill element: a:noFill, a:solidFill, a:gradFill,
// a:blipFill, a:pattFill or a:grpFill, or the p:blipFill, pic:blipFill or
// xdr:blipFill of a picture. Anything else is [FillUnset].
func ParseFill(n markup.Node) Fill {
	name := dmlName(n)
	if name == "" && n.LocalName() == "blipFill" {
		name = "blipFill"
	}
	k := FillKind(max(slices.Index(fillElements, name), 0))
	f := Fill{Kind: k}
	switch k {
	case SolidFill:
		f.Color = colorIn(n)
	case GradientFill:
		g := &Gradient{Flip: attr(n, "flip"), Rotate: boolAttr(n, "rotWithShape"), TileRect: relativeRect(dml(n, "tileRect"))}
		for gs := range dml(n, "gsLst").Elements() {
			if dmlName(gs) == "gs" && len(g.Stops) < maxGradientStops {
				g.Stops = append(g.Stops, GradientStop{pctAttr(gs, "pos").Value, colorIn(gs)})
			}
		}
		if lin := dml(n, "lin"); !lin.IsZero() {
			g.Linear, g.Angle, g.Scaled = true, angleAttr(lin, "ang").Value, boolAttr(lin, "scaled")
		}
		if path := dml(n, "path"); !path.IsZero() {
			g.Path = attr(path, "path")
			if g.Path == "" {
				g.Path = "shape"
			}
			g.FillTo = relativeRect(dml(path, "fillToRect"))
		}
		f.Gradient = g
	case PatternFill:
		f.Pattern = &Pattern{attr(n, "prst"), colorIn(dml(n, "fgClr")), colorIn(dml(n, "bgClr"))}
	case PictureFill:
		blip := dml(n, "blip")
		b := &BlipFill{Embed: relAttr(blip, "embed"), Link: relAttr(blip, "link"),
			Source: relativeRect(dml(n, "srcRect")), Rotate: boolAttr(n, "rotWithShape"), DPI: intAttr(n, "dpi"),
			Effects: parseBlipEffects(blip)}
		if s := dml(n, "stretch"); !s.IsZero() {
			b.Stretch = relativeRect(dml(s, "fillRect"))
			b.Stretch.Set = true
		}
		if t := dml(n, "tile"); !t.IsZero() {
			b.Tile = &Tile{emuAttr(t, "tx").Value, emuAttr(t, "ty").Value,
				pctAttr(t, "sx").Or(Percent100), pctAttr(t, "sy").Or(Percent100), attr(t, "flip"), attr(t, "algn")}
		}
		f.Picture = b
	}
	return f
}

// fillIn returns the fill among the children of n.
func fillIn(n markup.Node) Fill {
	for e := range consumer.Children(n) {
		if dmlName(e) != "" {
			if f := ParseFill(e); f.Kind != FillUnset {
				return f
			}
		}
	}
	return Fill{}
}

func (f Fill) write(w *xw) {
	if f.Kind == FillUnset || int(f.Kind) >= len(fillElements) {
		return
	}
	name := fillElements[f.Kind]
	switch f.Kind {
	case NoFill, GroupFill:
		w.leaf(name)
	case SolidFill:
		w.start(name)
		f.Color.write(w)
		w.end()
	case GradientFill:
		g := f.Gradient
		if g == nil {
			g = &Gradient{}
		}
		w.start(name, "flip", g.Flip, "rotWithShape", optBool(g.Rotate))
		if len(g.Stops) > 0 {
			w.start("gsLst")
			for _, s := range g.Stops {
				w.start("gs", "pos", itoa(s.Position))
				s.Color.write(w)
				w.end()
			}
			w.end()
		}
		if g.Linear {
			w.leaf("lin", "ang", itoa(g.Angle), "scaled", optBool(g.Scaled))
		} else if g.Path != "" {
			w.start("path", "path", g.Path)
			w.relativeRect("fillToRect", g.FillTo)
			w.end()
		}
		w.relativeRect("tileRect", g.TileRect)
		w.end()
	case PatternFill:
		p := f.Pattern
		if p == nil {
			p = &Pattern{}
		}
		w.start(name, "prst", p.Preset)
		for _, c := range []struct {
			name  string
			color Color
		}{{"fgClr", p.Foreground}, {"bgClr", p.Background}} {
			if c.color.IsSet() {
				w.start(c.name)
				c.color.write(w)
				w.end()
			}
		}
		w.end()
	case PictureFill:
		b := f.Picture
		if b == nil {
			b = &BlipFill{}
		}
		w.start(name, "dpi", optItoa(b.DPI), "rotWithShape", optBool(b.Rotate))
		if effects := blipEffectsXML(b.Effects); b.Embed != "" || b.Link != "" || effects != "" {
			w.start("blip", "r:embed", b.Embed, "r:link", b.Link)
			if effects != "" {
				w.seal()
				w.WriteString(effects)
			}
			w.end()
		}
		w.relativeRect("srcRect", b.Source)
		w.fillMode(*b)
		w.end()
	}
}

// fillMode writes a:tile or a:stretch.
func (w *xw) fillMode(b BlipFill) {
	if t := b.Tile; t != nil {
		w.leaf("tile", "tx", itoa(t.OffsetX), "ty", itoa(t.OffsetY), "sx", itoa(t.ScaleX), "sy", itoa(t.ScaleY),
			"flip", t.Flip, "algn", t.Align)
	} else if b.Stretch.Set {
		w.start("stretch")
		w.relativeRect("fillRect", b.Stretch)
		w.end()
	}
}

// XML returns the fill element, with the prefix "a", or "" when unset.
func (f Fill) XML() string {
	var w xw
	f.write(&w)
	return w.String()
}

// Resolve returns the fill with every colour made absolute, as
// [Color.Absolute] does. The receiver is not changed.
func (f Fill) Resolve(ctx ColorContext) Fill {
	switch {
	case f.Kind == SolidFill:
		f.Color = f.Color.Absolute(ctx)
	case f.Gradient != nil:
		g := *f.Gradient
		g.Stops = slices.Clone(g.Stops)
		for i := range g.Stops {
			g.Stops[i].Color = g.Stops[i].Color.Absolute(ctx)
		}
		f.Gradient = &g
	case f.Pattern != nil:
		p := *f.Pattern
		p.Foreground, p.Background = p.Foreground.Absolute(ctx), p.Background.Absolute(ctx)
		f.Pattern = &p
	case f.Picture != nil:
		b := *f.Picture
		if b.Effects != nil {
			b.Effects = resolveBlipEffects(b.Effects, ctx)
		}
		f.Picture = &b
	}
	return f
}
