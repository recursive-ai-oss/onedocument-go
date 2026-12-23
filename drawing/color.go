package drawing

import (
	"encoding/hex"
	"image/color"
	"math"
	"slices"
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

// RGB is an opaque sRGB colour.
type RGB struct{ R, G, B uint8 }

// Hex returns the colour as "RRGGBB".
func (c RGB) Hex() string {
	const digits = "0123456789ABCDEF"
	return string([]byte{
		digits[c.R>>4], digits[c.R&15], digits[c.G>>4], digits[c.G&15], digits[c.B>>4], digits[c.B&15],
	})
}

// ParseRGB reads "RRGGBB", or "AARRGGBB" as spreadsheets write it, whose alpha
// is ignored.
func ParseRGB(s string) (RGB, bool) {
	if len(s) == 8 {
		s = s[2:]
	}
	var b [3]byte
	if len(s) != 6 {
		return RGB{}, false
	}
	if _, err := hex.Decode(b[:], []byte(s)); err != nil {
		return RGB{}, false
	}
	return RGB{b[0], b[1], b[2]}, true
}

// ColorKind says how a [Color] is written.
type ColorKind uint8

// The kinds of colour, ECMA-376 Part 1, 20.1.2.3.
const (
	// ColorUnset is the zero Color: none is written.
	ColorUnset     ColorKind = iota
	ColorRGB                 // a:srgbClr
	ColorLinearRGB           // a:scrgbClr
	ColorHSL                 // a:hslClr
	ColorSystem              // a:sysClr
	ColorPreset              // a:prstClr
	ColorTheme               // a:schemeClr
)

var colorElements = [...]string{"", "srgbClr", "scrgbClr", "hslClr", "sysClr", "prstClr", "schemeClr"}

// PlaceholderColor is the scheme colour name that stands for the colour of the
// style reference that used a theme style.
const PlaceholderColor = "phClr"

// ColorOp is a colour transform, ECMA-376 Part 1, 20.1.2.3.
type ColorOp uint8

// The colour transforms. Each is named after its element.
const (
	OpTint ColorOp = iota + 1
	OpShade
	OpComp
	OpInv
	OpGray
	OpAlpha
	OpAlphaOff
	OpAlphaMod
	OpHue
	OpHueOff
	OpHueMod
	OpSat
	OpSatOff
	OpSatMod
	OpLum
	OpLumOff
	OpLumMod
	OpRed
	OpRedOff
	OpRedMod
	OpGreen
	OpGreenOff
	OpGreenMod
	OpBlue
	OpBlueOff
	OpBlueMod
	OpGamma
	OpInvGamma
)

var opNames = [...]string{"", "tint", "shade", "comp", "inv", "gray", "alpha", "alphaOff", "alphaMod",
	"hue", "hueOff", "hueMod", "sat", "satOff", "satMod", "lum", "lumOff", "lumMod", "red", "redOff", "redMod",
	"green", "greenOff", "greenMod", "blue", "blueOff", "blueMod", "gamma", "invGamma"}

// String returns the element name of the transform.
func (o ColorOp) String() string {
	if int(o) < len(opNames) {
		return opNames[o]
	}
	return "op(" + strconv.Itoa(int(o)) + ")"
}

func (o ColorOp) valueless() bool {
	return o == OpComp || o == OpInv || o == OpGray || o == OpGamma || o == OpInvGamma
}

// ColorTransform is one transform and its val: a [Percentage], or an [Angle]
// for [OpHue] and [OpHueOff].
type ColorTransform struct {
	Op  ColorOp
	Val int32
}

// maxColorTransforms bounds the transforms read from one colour; real files
// write a handful.
const maxColorTransforms = 64

// Color is a DrawingML colour as written: a base colour and transforms applied
// to it in order. It is immutable; [Color.With] returns a new one.
type Color struct {
	kind ColorKind
	// rgb is the sRGB value, or the lastClr of a system colour.
	rgb    RGB
	hasRGB bool
	name   string
	v      [3]int32 // scrgbClr r, g, b; hslClr hue, sat, lum
	ops    []ColorTransform
}

// SRGB returns the colour of an sRGB value.
func SRGB(c RGB) Color { return Color{kind: ColorRGB, rgb: c, hasRGB: true} }

// ThemeColorRef returns a scheme colour: "accent1", "tx1", "dk2", "phClr" and
// so on.
func ThemeColorRef(name string) Color { return Color{kind: ColorTheme, name: name} }

// PresetColor returns a named colour of ST_PresetColorVal.
func PresetColor(name string) Color { return Color{kind: ColorPreset, name: name} }

// SystemColor returns a system colour with the value it last had.
func SystemColor(name string, last RGB) Color {
	return Color{kind: ColorSystem, name: name, rgb: last, hasRGB: true}
}

// Kind returns how the colour is written.
func (c Color) Kind() ColorKind { return c.kind }

// IsSet reports whether there is a colour.
func (c Color) IsSet() bool { return c.kind != ColorUnset }

// Name returns the name of a scheme, system or preset colour.
func (c Color) Name() string { return c.name }

// Transforms returns the transforms in the order they apply.
func (c Color) Transforms() []ColorTransform { return slices.Clone(c.ops) }

// With returns the colour with one more transform.
func (c Color) With(op ColorOp, val int32) Color {
	c.ops = append(slices.Clip(c.ops), ColorTransform{op, val})
	return c
}

// ParseColor reads a colour element such as a:schemeClr. It returns the zero
// Color for anything else, including a colour whose value cannot be read.
// Transforms that are not known, and those beyond the sixty-fourth, are
// ignored.
func ParseColor(n markup.Node) Color {
	var c Color
	switch dmlName(n) {
	case "srgbClr":
		rgb, ok := ParseRGB(attr(n, "val"))
		if !ok {
			return Color{}
		}
		c = SRGB(rgb)
	case "scrgbClr":
		c.kind = ColorLinearRGB
		for i, a := range [3]string{"r", "g", "b"} {
			c.v[i] = int32(pctAttr(n, a).Value)
		}
	case "hslClr":
		c.kind = ColorHSL
		c.v = [3]int32{int32(angleAttr(n, "hue").Value), int32(pctAttr(n, "sat").Value), int32(pctAttr(n, "lum").Value)}
	case "sysClr":
		c.kind, c.name = ColorSystem, attr(n, "val")
		c.rgb, c.hasRGB = ParseRGB(attr(n, "lastClr"))
	case "prstClr":
		c.kind, c.name = ColorPreset, attr(n, "val")
	case "schemeClr":
		c.kind, c.name = ColorTheme, attr(n, "val")
	default:
		return Color{}
	}
	for child := range n.Elements() {
		name := dmlName(child)
		if name == "" || len(c.ops) == maxColorTransforms {
			continue
		}
		op := ColorOp(slices.Index(opNames[1:], name) + 1)
		if op == 0 {
			continue
		}
		var val int32
		switch {
		case op.valueless():
		case op == OpHue || op == OpHueOff:
			v := angleAttr(child, "val")
			if !v.Set {
				continue
			}
			val = int32(v.Value)
		default:
			v := pctAttr(child, "val")
			if !v.Set {
				continue
			}
			val = int32(v.Value)
		}
		c.ops = append(c.ops, ColorTransform{op, val})
	}
	return c
}

// colorIn returns the colour element among the children of n.
func colorIn(n markup.Node) Color {
	for e := range consumer.Children(n) {
		if c := ParseColor(e); c.IsSet() {
			return c
		}
	}
	return Color{}
}

func (c Color) write(w *xw) {
	if !c.IsSet() {
		return
	}
	var attrs []string
	switch c.kind {
	case ColorRGB:
		attrs = []string{"val", c.rgb.Hex()}
	case ColorLinearRGB:
		attrs = []string{"r", itoa(c.v[0]), "g", itoa(c.v[1]), "b", itoa(c.v[2])}
	case ColorHSL:
		attrs = []string{"hue", itoa(c.v[0]), "sat", itoa(c.v[1]), "lum", itoa(c.v[2])}
	case ColorSystem:
		attrs = []string{"val", c.name}
		if c.hasRGB {
			attrs = append(attrs, "lastClr", c.rgb.Hex())
		}
	default:
		attrs = []string{"val", c.name}
	}
	w.start(colorElements[c.kind], attrs...)
	for _, t := range c.ops {
		if t.Op.valueless() {
			w.leaf(t.Op.String())
		} else {
			w.leaf(t.Op.String(), "val", itoa(t.Val))
		}
	}
	w.end()
}

// XML returns the colour element, with the prefix "a", or "" when unset.
func (c Color) XML() string {
	var w xw
	c.write(&w)
	return w.String()
}

// ColorContext is what a [Color] needs to become a colour that can be painted.
// The zero value resolves everything but scheme colours.
type ColorContext struct {
	// Scheme is the theme's colour scheme.
	Scheme *ThemeColors
	// Map is the colour map of the slide, sheet or document; nil is
	// [DefaultColorMap].
	Map *ColorMap
	// Placeholder is what phClr stands for.
	Placeholder Color
	// System gives the value of a system colour; when it is nil or returns
	// false the colour's lastClr is used, and failing that the value Windows
	// uses by default.
	System func(name string) (RGB, bool)
}

// systemColors are the Windows defaults for the names that matter when a file
// gives no lastClr.
var systemColors = map[string]RGB{
	"window": {255, 255, 255}, "windowText": {}, "btnFace": {240, 240, 240}, "btnText": {},
	"highlight": {0, 120, 215}, "highlightText": {255, 255, 255}, "grayText": {109, 109, 109},
	"infoBk": {255, 255, 225}, "infoText": {}, "menu": {240, 240, 240}, "menuText": {},
	"captionText": {}, "btnHighlight": {255, 255, 255}, "btnShadow": {160, 160, 160},
}

// rgba is a colour with channels from 0 to 1.
type rgba struct{ r, g, b, a float64 }

// Resolve returns the colour with its transforms applied. It reports false, and
// opaque black, when there is no colour or its name is unknown.
//
// tint, shade and the red, green and blue transforms work in linear light; hue,
// saturation and luminance work on the HSL form of the sRGB values.
func (c Color) Resolve(ctx ColorContext) (color.NRGBA, bool) {
	v, ok := c.resolve(ctx, 0)
	if !ok {
		return color.NRGBA{A: 255}, false
	}
	return color.NRGBA{to255(v.r), to255(v.g), to255(v.b), to255(v.a)}, true
}

// Absolute returns the colour as an sRGB colour carrying at most an alpha
// transform, so that it no longer depends on ctx. It returns the zero Color
// when the colour cannot be resolved.
func (c Color) Absolute(ctx ColorContext) Color {
	v, ok := c.resolve(ctx, 0)
	if !ok {
		return Color{}
	}
	out := SRGB(RGB{to255(v.r), to255(v.g), to255(v.b)})
	if v.a < 1 {
		out = out.With(OpAlpha, int32(math.Round(float64(v.a*100000))))
	}
	return out
}

func to255(v float64) uint8 { return uint8(math.Round(float64(clamp01(v) * 255))) }

func clamp01(v float64) float64 { return min(max(v, 0), 1) }

func from8(c RGB) rgba {
	return rgba{float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255, 1}
}

// linear and encoded convert between sRGB and linear light (IEC 61966-2-1).
func linear(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func encoded(v float64) float64 {
	if v <= 0.0031308 {
		return v * 12.92
	}
	return float64(1.055*math.Pow(v, 1/2.4)) - 0.055
}

// depth guards against a placeholder that is itself phClr.
func (c Color) resolve(ctx ColorContext, depth int) (rgba, bool) {
	var v rgba
	switch c.kind {
	case ColorRGB:
		v = from8(c.rgb)
	case ColorLinearRGB:
		v = rgba{encoded(clamp01(float64(c.v[0]) / 100000)), encoded(clamp01(float64(c.v[1]) / 100000)),
			encoded(clamp01(float64(c.v[2]) / 100000)), 1}
	case ColorHSL:
		v = fromHSL(wrap(float64(c.v[0])/float64(360*Degree)), clamp01(float64(c.v[1])/100000), clamp01(float64(c.v[2])/100000), 1)
	case ColorSystem:
		rgb, ok := RGB{}, false
		if ctx.System != nil {
			rgb, ok = ctx.System(c.name)
		}
		if !ok {
			rgb, ok = c.rgb, c.hasRGB
		}
		if !ok {
			rgb, ok = systemColors[c.name]
		}
		if !ok {
			return v, false
		}
		v = from8(rgb)
	case ColorPreset:
		rgb, ok := presetColors[c.name]
		if !ok {
			return v, false
		}
		v = from8(rgb)
	case ColorTheme:
		var base Color
		switch {
		case c.name == PlaceholderColor:
			base = ctx.Placeholder
		case ctx.Scheme != nil:
			m := DefaultColorMap
			if ctx.Map != nil {
				m = *ctx.Map
			}
			slot, ok := m.Slot(c.name)
			if !ok {
				return v, false
			}
			base = ctx.Scheme.Colors[slot]
		}
		if depth > 1 || !base.IsSet() {
			return v, false
		}
		var ok bool
		if v, ok = base.resolve(ctx, depth+1); !ok {
			return v, false
		}
	default:
		return v, false
	}
	for _, t := range c.ops {
		v = t.apply(v)
	}
	return v, true
}

func (t ColorTransform) apply(v rgba) rgba {
	p := float64(t.Val) / 100000
	turn := float64(t.Val) / float64(360*Degree)
	channels := func(f func(float64) float64) {
		v.r, v.g, v.b = f(v.r), f(v.g), f(v.b)
	}
	inLinear := func(x *float64, f func(float64) float64) {
		*x = encoded(clamp01(f(linear(*x))))
	}
	hsl := func(f func(h, s, l float64) (float64, float64, float64)) {
		h, s, l := toHSL(v)
		h, s, l = f(h, s, l)
		v = fromHSL(wrap(h), clamp01(s), clamp01(l), v.a)
	}
	switch t.Op {
	case OpTint:
		channels(func(x float64) float64 { return encoded(clamp01(float64(linear(x)*p) + (1 - p))) })
	case OpShade:
		channels(func(x float64) float64 { return encoded(clamp01(float64(linear(x) * p))) })
	case OpComp:
		sum := max(v.r, v.g, v.b) + min(v.r, v.g, v.b)
		channels(func(x float64) float64 { return clamp01(sum - x) })
	case OpInv:
		channels(func(x float64) float64 { return encoded(clamp01(1 - linear(x))) })
	case OpGray:
		// As PowerPoint computes it: the weights apply to the sRGB values, not
		// to linear light.
		y := float64(0.2126*v.r) + float64(0.7152*v.g)
		y += float64(0.0722 * v.b)
		channels(func(float64) float64 { return clamp01(y) })
	case OpGamma:
		channels(encoded)
	case OpInvGamma:
		channels(linear)
	case OpAlpha:
		v.a = clamp01(p)
	case OpAlphaOff:
		v.a = clamp01(v.a + p)
	case OpAlphaMod:
		v.a = clamp01(float64(v.a * p))
	case OpHue:
		hsl(func(_, s, l float64) (float64, float64, float64) { return turn, s, l })
	case OpHueOff:
		hsl(func(h, s, l float64) (float64, float64, float64) { return h + turn, s, l })
	case OpHueMod:
		hsl(func(h, s, l float64) (float64, float64, float64) { return float64(h * p), s, l })
	case OpSat:
		hsl(func(h, _, l float64) (float64, float64, float64) { return h, p, l })
	case OpSatOff:
		hsl(func(h, s, l float64) (float64, float64, float64) { return h, s + p, l })
	case OpSatMod:
		hsl(func(h, s, l float64) (float64, float64, float64) { return h, float64(s * p), l })
	case OpLum:
		hsl(func(h, s, _ float64) (float64, float64, float64) { return h, s, p })
	case OpLumOff:
		hsl(func(h, s, l float64) (float64, float64, float64) { return h, s, l + p })
	case OpLumMod:
		hsl(func(h, s, l float64) (float64, float64, float64) { return h, s, float64(l * p) })
	case OpRed:
		v.r = encoded(clamp01(p))
	case OpRedOff:
		inLinear(&v.r, func(x float64) float64 { return x + p })
	case OpRedMod:
		inLinear(&v.r, func(x float64) float64 { return float64(x * p) })
	case OpGreen:
		v.g = encoded(clamp01(p))
	case OpGreenOff:
		inLinear(&v.g, func(x float64) float64 { return x + p })
	case OpGreenMod:
		inLinear(&v.g, func(x float64) float64 { return float64(x * p) })
	case OpBlue:
		v.b = encoded(clamp01(p))
	case OpBlueOff:
		inLinear(&v.b, func(x float64) float64 { return x + p })
	case OpBlueMod:
		inLinear(&v.b, func(x float64) float64 { return float64(x * p) })
	}
	return v
}

// wrap brings a hue, in turns, into [0, 1).
func wrap(h float64) float64 { return h - math.Floor(h) }

func toHSL(v rgba) (h, s, l float64) {
	hi, lo := max(v.r, v.g, v.b), min(v.r, v.g, v.b)
	l = (hi + lo) / 2
	d := hi - lo
	if d <= 0 {
		return 0, 0, l
	}
	if l > 0.5 {
		s = d / (2 - hi - lo)
	} else {
		s = d / (hi + lo)
	}
	switch hi {
	case v.r:
		h = (v.g - v.b) / d
		if h < 0 {
			h += 6
		}
	case v.g:
		h = (v.b-v.r)/d + 2
	default:
		h = (v.r-v.g)/d + 4
	}
	return h / 6, s, l
}

func fromHSL(h, s, l, a float64) rgba {
	if s <= 0 {
		return rgba{l, l, l, a}
	}
	q := float64(l * (1 + s))
	if l >= 0.5 {
		q = l + s - float64(l*s)
	}
	p := float64(2*l) - q
	channel := func(t float64) float64 {
		t = wrap(t)
		switch {
		case t < 1.0/6:
			return p + float64((q-p)*6*t)
		case t < 0.5:
			return q
		case t < 2.0/3:
			return p + float64((q-p)*float64((2.0/3-t)*6))
		}
		return p
	}
	return rgba{channel(h + 1.0/3), channel(h), channel(h - 1.0/3), a}
}

// Spreadsheets and word processing documents apply their own tints and shades
// to theme colours, both to the HSL luminance rather than in linear light.

func scaleLum(c RGB, f func(l float64) float64) RGB {
	h, s, l := toHSL(from8(c))
	v := fromHSL(h, s, clamp01(f(l)), 1)
	return RGB{to255(v.r), to255(v.g), to255(v.b)}
}

// SheetTint applies the tint attribute of a spreadsheet colour, from -1
// (black) through 0 (unchanged) to 1 (white). ECMA-376 Part 1, 18.3.1.15. The
// result is Excel's to the unit: it works with hue, luminance and saturation
// as whole numbers of 240, and drops the fraction of the new luminance.
func SheetTint(c RGB, tint float64) RGB {
	if tint == 0 || math.IsNaN(tint) {
		return c
	}
	tint = max(-1, min(tint, 1))
	h, l, s := toHLS240(c)
	lum := float64(float64(l) * (1 + tint))
	if tint > 0 {
		lum = float64(float64(l)*(1-tint)) + float64(hlsMax*tint)
	}
	// Stored tints are 16-bit fractions, a little under the value meant.
	return fromHLS240(h, int(lum+0.01), s)
}

// The integer conversion between RGB and hue, luminance and saturation that
// Windows publishes, with a scale of 240.
const hlsMax = 240

func toHLS240(c RGB) (h, l, s int) {
	r, g, b := int(c.R), int(c.G), int(c.B)
	hi, lo := max(r, g, b), min(r, g, b)
	l = ((hi+lo)*hlsMax + 255) / 510
	if hi == lo {
		return hlsMax * 2 / 3, l, 0
	}
	d, sum := hi-lo, hi+lo
	if l > hlsMax/2 {
		sum = 510 - sum
	}
	s = (d*hlsMax + sum/2) / sum
	part := func(v int) int { return ((hi-v)*(hlsMax/6) + d/2) / d }
	switch hi {
	case r:
		h = part(b) - part(g)
	case g:
		h = hlsMax/3 + part(r) - part(b)
	default:
		h = 2*hlsMax/3 + part(g) - part(r)
	}
	return (h + hlsMax) % hlsMax, l, s
}

func fromHLS240(h, l, s int) RGB {
	if s == 0 {
		v := uint8((l*255 + hlsMax/2) / hlsMax)
		return RGB{v, v, v}
	}
	var m2 int
	if l <= hlsMax/2 {
		m2 = (l*(hlsMax+s) + hlsMax/2) / hlsMax
	} else {
		m2 = l + s - (l*s+hlsMax/2)/hlsMax
	}
	m1 := 2*l - m2
	channel := func(h int) uint8 {
		h = (h + hlsMax) % hlsMax
		v := m1
		switch {
		case h < hlsMax/6:
			v = m1 + ((m2-m1)*h+hlsMax/12)/(hlsMax/6)
		case h < hlsMax/2:
			v = m2
		case h < hlsMax*2/3:
			v = m1 + ((m2-m1)*(hlsMax*2/3-h)+hlsMax/12)/(hlsMax/6)
		}
		return uint8((v*255 + hlsMax/2) / hlsMax)
	}
	return RGB{channel(h + hlsMax/3), channel(h), channel(h - hlsMax/3)}
}

// wordLum applies f to the luminance the way Word does for theme colours. A
// grey is scaled exactly. For other colours Word works to a limited precision:
// holding hue, saturation and luminance to three decimals and truncating the
// channels gives the values Word stores beside w:themeColor, to within one unit
// of a channel.
func wordLum(c RGB, f func(l float64) float64) RGB {
	h, s, l := toHSL(from8(c))
	if s == 0 {
		v := to255(f(l))
		return RGB{v, v, v}
	}
	mil := func(v float64) float64 { return math.Round(float64(v*1000)) / 1000 }
	l = math.Floor(float64(clamp01(f(mil(l)))*1000)+1e-9) / 1000
	v := fromHSL(mil(h), mil(s), l, 1)
	cut := func(x float64) uint8 { return uint8(min(math.Floor(float64(x*255)+0.1), 255)) }
	return RGB{cut(v.r), cut(v.g), cut(v.b)}
}

// DocumentShade applies w:themeShade: the share of the luminance kept, out of 255.
// ECMA-376 Part 1, 17.3.2.6.
func DocumentShade(c RGB, shade uint8) RGB {
	return wordLum(c, func(l float64) float64 { return float64(l * (float64(shade) / 255)) })
}

// DocumentTint applies w:themeTint: the luminance moves towards white, keeping the
// share tint/255 of the difference. ECMA-376 Part 1, 17.3.2.6.
func DocumentTint(c RGB, tint uint8) RGB {
	t := float64(tint) / 255
	return wordLum(c, func(l float64) float64 { return float64(l*t) + (1 - t) })
}
