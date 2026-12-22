package drawing

import "recursiveai.org/go/onedocument/markup"

// Shadow is an outer, inner or preset shadow.
type Shadow struct {
	Color     Color
	Blur      EMU
	Distance  EMU
	Direction Angle
	// The rest apply to outer shadows: scale and skew of the shadow, its
	// alignment, and whether it turns with the shape.
	ScaleX, ScaleY Percentage
	SkewX, SkewY   Angle
	Align          string
	Rotate         bool
	Preset         string // "shdw1" to "shdw20" for a preset shadow
}

// Glow is a coloured blur around a shape.
type Glow struct {
	Color  Color
	Radius EMU
}

// Blur blurs the whole shape.
type Blur struct {
	Radius EMU
	Grow   bool
}

// Reflection is a mirrored image below or beside a shape.
type Reflection struct {
	Blur                      EMU
	StartAlpha, StartPosition Percentage
	EndAlpha, EndPosition     Percentage
	Distance                  EMU
	Direction, FadeDirection  Angle
	ScaleX, ScaleY            Percentage
	SkewX, SkewY              Angle
	Align                     string
	Rotate                    bool
}

// Effects is an effect list, a:effectLst. Set reports that a list is written;
// a set list without members means that there are no effects, which is not
// the same as inheriting them.
type Effects struct {
	Set          bool
	Blur         *Blur
	Glow         *Glow
	InnerShadow  *Shadow
	OuterShadow  *Shadow
	PresetShadow *Shadow
	Reflection   *Reflection
	SoftEdge     Opt[EMU] // the radius of a:softEdge
}

func shadow(n markup.Node) *Shadow {
	return &Shadow{
		Color: colorIn(n), Blur: emuAttr(n, "blurRad").Value, Distance: emuAttr(n, "dist").Value,
		Direction: angleAttr(n, "dir").Value,
		ScaleX:    pctAttr(n, "sx").Or(Percent100), ScaleY: pctAttr(n, "sy").Or(Percent100),
		SkewX: angleAttr(n, "kx").Value, SkewY: angleAttr(n, "ky").Value,
		Align: str(n, "algn").Or("b"), Rotate: boolAttr(n, "rotWithShape").Or(true),
		Preset: attr(n, "prst"),
	}
}

// ParseEffects reads a:effectLst. The zero node gives the zero Effects.
func ParseEffects(n markup.Node) Effects {
	e := Effects{Set: !n.IsZero()}
	for c := range consumer.Children(n) {
		switch dmlName(c) {
		case "blur":
			e.Blur = &Blur{emuAttr(c, "rad").Value, boolAttr(c, "grow").Or(true)}
		case "glow":
			e.Glow = &Glow{colorIn(c), emuAttr(c, "rad").Value}
		case "innerShdw":
			e.InnerShadow = shadow(c)
		case "outerShdw":
			e.OuterShadow = shadow(c)
		case "prstShdw":
			e.PresetShadow = shadow(c)
		case "softEdge":
			e.SoftEdge = Some(emuAttr(c, "rad").Value)
		case "reflection":
			e.Reflection = &Reflection{
				Blur:       emuAttr(c, "blurRad").Value,
				StartAlpha: pctAttr(c, "stA").Or(Percent100), StartPosition: pctAttr(c, "stPos").Value,
				EndAlpha: pctAttr(c, "endA").Value, EndPosition: pctAttr(c, "endPos").Or(Percent100),
				Distance: emuAttr(c, "dist").Value, Direction: angleAttr(c, "dir").Value,
				FadeDirection: angleAttr(c, "fadeDir").Or(90 * Degree),
				ScaleX:        pctAttr(c, "sx").Or(Percent100), ScaleY: pctAttr(c, "sy").Or(Percent100),
				SkewX: angleAttr(c, "kx").Value, SkewY: angleAttr(c, "ky").Value,
				Align: str(c, "algn").Or("b"), Rotate: boolAttr(c, "rotWithShape").Or(true),
			}
		}
	}
	return e
}

// effectsIn reads the effect list among the children of n.
func effectsIn(n markup.Node) Effects { return ParseEffects(dml(n, "effectLst")) }

// unless returns "" for the default value of an attribute.
func unless[T ~int | ~int32 | ~int64](v, def T) string {
	if v == def {
		return ""
	}
	return itoa(v)
}

func unlessTrue(b bool) string {
	if b {
		return ""
	}
	return "0"
}

func unlessBottom(s string) string {
	if s == "b" {
		return ""
	}
	return s
}

func (w *xw) effects(e Effects) {
	if !e.Set {
		return
	}
	w.start("effectLst")
	if b := e.Blur; b != nil {
		w.leaf("blur", "rad", itoa(b.Radius), "grow", unlessTrue(b.Grow))
	}
	if g := e.Glow; g != nil {
		w.start("glow", "rad", itoa(g.Radius))
		g.Color.write(w)
		w.end()
	}
	if s := e.InnerShadow; s != nil {
		w.start("innerShdw", "blurRad", unless(s.Blur, 0), "dist", unless(s.Distance, 0), "dir", unless(s.Direction, 0))
		s.Color.write(w)
		w.end()
	}
	if s := e.OuterShadow; s != nil {
		w.start("outerShdw", "blurRad", unless(s.Blur, 0), "dist", unless(s.Distance, 0), "dir", unless(s.Direction, 0),
			"sx", unless(s.ScaleX, Percent100), "sy", unless(s.ScaleY, Percent100),
			"kx", unless(s.SkewX, 0), "ky", unless(s.SkewY, 0),
			"algn", unlessBottom(s.Align), "rotWithShape", unlessTrue(s.Rotate))
		s.Color.write(w)
		w.end()
	}
	if s := e.PresetShadow; s != nil {
		w.start("prstShdw", "prst", s.Preset, "dist", unless(s.Distance, 0), "dir", unless(s.Direction, 0))
		s.Color.write(w)
		w.end()
	}
	if r := e.Reflection; r != nil {
		w.leaf("reflection", "blurRad", unless(r.Blur, 0),
			"stA", unless(r.StartAlpha, Percent100), "stPos", unless(r.StartPosition, 0),
			"endA", unless(r.EndAlpha, 0), "endPos", unless(r.EndPosition, Percent100),
			"dist", unless(r.Distance, 0), "dir", unless(r.Direction, 0), "fadeDir", unless(r.FadeDirection, 90*Degree),
			"sx", unless(r.ScaleX, Percent100), "sy", unless(r.ScaleY, Percent100),
			"kx", unless(r.SkewX, 0), "ky", unless(r.SkewY, 0),
			"algn", unlessBottom(r.Align), "rotWithShape", unlessTrue(r.Rotate))
	}
	if e.SoftEdge.Set {
		w.leaf("softEdge", "rad", itoa(e.SoftEdge.Value))
	}
	w.end()
}

// XML returns the effect list element, or "" when unset.
func (e Effects) XML() string {
	var w xw
	w.effects(e)
	return w.String()
}

// Resolve returns the effects with every colour made absolute.
func (e Effects) Resolve(ctx ColorContext) Effects {
	abs := func(s *Shadow) *Shadow {
		if s == nil {
			return nil
		}
		c := *s
		c.Color = c.Color.Absolute(ctx)
		return &c
	}
	e.InnerShadow, e.OuterShadow, e.PresetShadow = abs(e.InnerShadow), abs(e.OuterShadow), abs(e.PresetShadow)
	if e.Glow != nil {
		g := *e.Glow
		g.Color = g.Color.Absolute(ctx)
		e.Glow = &g
	}
	return e
}
