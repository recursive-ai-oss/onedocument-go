package drawing

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// BlipEffect is one change made to the pixels of a picture as it is shown,
// such as a recolouring (ECMA-376 Part 1, 20.1.8). Kind is the element name
// and says which fields are used:
//
//	alphaBiLevel, biLevel  Amount: the threshold
//	alphaModFix            Amount: the opacity kept
//	alphaRepl              Amount: the opacity given
//	alphaCeiling, alphaFloor, alphaInv, grayscl: none; alphaInv may have Color
//	blur                   Radius, Grow
//	clrChange              Color becomes Color2; UseAlpha
//	clrRepl                Color
//	duotone                Color for the darks, Color2 for the lights
//	fillOverlay            Blend, Fill
//	hsl                    Hue, Saturation, Luminance offsets
//	lum                    Brightness, Contrast
//	tint                   Hue, Amount
type BlipEffect struct {
	Kind                 string
	Amount               Percentage
	Brightness, Contrast Percentage
	Hue                  Angle
	Saturation           Percentage
	Luminance            Percentage
	Radius               EMU
	Grow                 bool
	Color, Color2        Color
	UseAlpha             bool
	Blend                string // "over", "mult", "screen", "darken" or "lighten"
	Fill                 *Fill
}

// The effects of a:blip that have a [BlipEffect]. a:alphaMod holds a tree of
// effects and stays as it is in the markup.
var blipEffectNames = []string{"alphaBiLevel", "alphaCeiling", "alphaFloor", "alphaInv", "alphaModFix",
	"alphaRepl", "biLevel", "blur", "clrChange", "clrRepl", "duotone", "fillOverlay", "grayscl", "hsl", "lum", "tint"}

// maxBlipEffects bounds the effects read from one picture.
const maxBlipEffects = 256

// parseBlipEffects returns the effects of a:blip in order; never nil.
func parseBlipEffects(blip markup.Node) []BlipEffect {
	out := []BlipEffect{}
	for c := range consumer.Children(blip) {
		name := dmlName(c)
		if !slices.Contains(blipEffectNames, name) || len(out) == maxBlipEffects {
			continue
		}
		e := BlipEffect{Kind: name}
		switch name {
		case "alphaBiLevel", "biLevel":
			e.Amount = pctAttr(c, "thresh").Value
		case "alphaModFix":
			e.Amount = pctAttr(c, "amt").Or(Percent100)
		case "alphaRepl":
			e.Amount = pctAttr(c, "a").Value
		case "alphaInv", "clrRepl":
			e.Color = colorIn(c)
		case "blur":
			e.Radius, e.Grow = emuAttr(c, "rad").Value, boolAttr(c, "grow").Or(true)
		case "clrChange":
			e.Color, e.Color2 = colorIn(dml(c, "clrFrom")), colorIn(dml(c, "clrTo"))
			e.UseAlpha = boolAttr(c, "useA").Or(true)
		case "duotone":
			i := 0
			for col := range consumer.Children(c) {
				if parsed := ParseColor(col); parsed.IsSet() {
					if i == 0 {
						e.Color = parsed
					} else if i == 1 {
						e.Color2 = parsed
					}
					i++
				}
			}
		case "fillOverlay":
			f := fillIn(c)
			// An overlay of a picture is not followed further.
			e.Blend, e.Fill = attr(c, "blend"), &f
		case "hsl":
			e.Hue, e.Saturation, e.Luminance = angleAttr(c, "hue").Value, pctAttr(c, "sat").Value, pctAttr(c, "lum").Value
		case "lum":
			e.Brightness, e.Contrast = pctAttr(c, "bright").Value, pctAttr(c, "contrast").Value
		case "tint":
			e.Hue, e.Amount = angleAttr(c, "hue").Value, pctAttr(c, "amt").Value
		}
		out = append(out, e)
	}
	return out
}

func (w *xw) blipEffect(e BlipEffect) {
	switch e.Kind {
	case "alphaBiLevel", "biLevel":
		w.leaf(e.Kind, "thresh", itoa(e.Amount))
	case "alphaModFix":
		w.leaf(e.Kind, "amt", unless(e.Amount, Percent100))
	case "alphaRepl":
		w.leaf(e.Kind, "a", itoa(e.Amount))
	case "alphaCeiling", "alphaFloor", "grayscl":
		w.leaf(e.Kind)
	case "alphaInv", "clrRepl":
		w.start(e.Kind)
		e.Color.write(w)
		w.end()
	case "blur":
		w.leaf(e.Kind, "rad", itoa(e.Radius), "grow", unlessTrue(e.Grow))
	case "clrChange":
		w.start(e.Kind, "useA", unlessTrue(e.UseAlpha))
		for _, side := range []struct {
			name  string
			color Color
		}{{"clrFrom", e.Color}, {"clrTo", e.Color2}} {
			w.start(side.name)
			side.color.write(w)
			w.end()
		}
		w.end()
	case "duotone":
		w.start(e.Kind)
		e.Color.write(w)
		e.Color2.write(w)
		w.end()
	case "fillOverlay":
		w.start(e.Kind, "blend", e.Blend)
		if e.Fill != nil {
			e.Fill.write(w)
		}
		w.end()
	case "hsl":
		w.leaf(e.Kind, "hue", unless(e.Hue, 0), "sat", unless(e.Saturation, 0), "lum", unless(e.Luminance, 0))
	case "lum":
		w.leaf(e.Kind, "bright", unless(e.Brightness, 0), "contrast", unless(e.Contrast, 0))
	case "tint":
		w.leaf(e.Kind, "hue", unless(e.Hue, 0), "amt", unless(e.Amount, 0))
	}
}

func blipEffectsXML(list []BlipEffect) string {
	var w xw
	for _, e := range list {
		w.blipEffect(e)
	}
	return w.String()
}

func resolveBlipEffects(list []BlipEffect, ctx ColorContext) []BlipEffect {
	list = slices.Clone(list)
	for i := range list {
		e := &list[i]
		e.Color, e.Color2 = e.Color.Absolute(ctx), e.Color2.Absolute(ctx)
		if e.Fill != nil {
			f := e.Fill.Resolve(ctx)
			e.Fill = &f
		}
	}
	return list
}

var blipFillSlots = slots{"blip", "srcRect", "tile stretch"}

// SetBlipFill writes b to a blipFill element, such as the p:blipFill of a
// picture, in place: what does not differ from b, and what b does not model,
// stays. Nil Effects keep the picture's effects; an empty, non-nil list
// removes them. FromTheme is ignored.
func SetBlipFill(n markup.Node, b BlipFill) error {
	if n.IsZero() {
		return errNoNode
	}
	was := *ParseFill(n).picture()
	if err := setChanged(n, []string{"dpi", optItoa(was.DPI), "rotWithShape", optBool(was.Rotate)},
		[]string{"dpi", optItoa(b.DPI), "rotWithShape", optBool(b.Rotate)}); err != nil {
		return err
	}
	blip := dml(n, "blip")
	setEffects := b.Effects != nil && blipEffectsXML(b.Effects) != blipEffectsXML(was.Effects)
	if blip.IsZero() && (b.Embed != "" || b.Link != "" || setEffects) {
		var err error
		if blip, err = blipFillSlots.ensure(n, 0, "blip"); err != nil {
			return err
		}
	}
	for _, rel := range [][3]string{{"embed", was.Embed, b.Embed}, {"link", was.Link, b.Link}} {
		switch {
		case rel[1] == rel[2]:
		case rel[2] == "":
			blip.RemoveAttr(RelationshipsNamespace, rel[0])
		default:
			if err := setRelAttr(blip, rel[0], rel[2]); err != nil {
				return err
			}
		}
	}
	if setEffects {
		if err := setBlipEffects(blip, b.Effects); err != nil {
			return err
		}
	}
	var w xw
	if was.Source != b.Source {
		w.relativeRect("srcRect", b.Source)
		if err := blipFillSlots.replace(n, 1, w.String()); err != nil {
			return err
		}
	}
	mode := func(b BlipFill) string {
		var w xw
		w.fillMode(b)
		return w.String()
	}
	if m := mode(b); m != mode(was) {
		return blipFillSlots.replace(n, 2, m)
	}
	return nil
}

func (f Fill) picture() *BlipFill {
	if f.Picture == nil {
		return &BlipFill{}
	}
	return f.Picture
}

// setRelAttr writes an attribute of the relationships namespace, declaring it
// where it is not in scope.
func setRelAttr(n markup.Node, name, value string) error {
	if n.SetAttr(RelationshipsNamespace, name, value) == nil {
		return nil
	}
	uri := RelationshipsNamespace
	if strings.HasPrefix(n.NamespaceURI(), "http://purl.oclc.org/") {
		uri = strictRelationships
	}
	if err := n.SetAttr(markup.XMLNSNamespace, "r", uri); err != nil {
		return err
	}
	return n.SetAttr(RelationshipsNamespace, name, value)
}

func setBlipEffects(blip markup.Node, list []BlipEffect) error {
	var old []markup.Node
	for c := range blip.Elements() {
		if slices.Contains(blipEffectNames, dmlName(c)) {
			old = append(old, c)
		}
	}
	for _, n := range old {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	ext := dml(blip, "extLst")
	for _, e := range list {
		var w xw
		w.blipEffect(e)
		if w.Len() == 0 {
			continue
		}
		var err error
		if ext.IsZero() {
			_, err = blip.AppendXML(declared(blip, w.String()))
		} else {
			_, err = ext.InsertXMLBefore(declared(blip, w.String()))
		}
		if err != nil {
			return err
		}
	}
	return nil
}
