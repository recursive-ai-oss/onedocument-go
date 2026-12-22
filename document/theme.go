package document

import (
	"math"
	"strconv"
	"strings"
)

// Theme fonts and colours of the document theme (ECMA-376 Part 1, 17.3.2.6,
// 17.3.2.26 and 20.1.6). Nothing outside this file knows how a theme is stored.

type theme struct {
	colors map[string]Color  // by scheme slot: dk1, lt1, ..., folHlink
	fonts  map[string]string // by theme font name, such as "minorHAnsi"
	mapped map[string]string // theme colour name to scheme slot
}

// The scheme slot of each theme colour name under the default colour map.
var themeSlots = map[string]string{
	"dark1": "dk1", "light1": "lt1", "dark2": "dk2", "light2": "lt2",
	"text1": "dk1", "background1": "lt1", "text2": "dk2", "background2": "lt2",
	"accent1": "accent1", "accent2": "accent2", "accent3": "accent3", "accent4": "accent4", "accent5": "accent5", "accent6": "accent6",
	"hyperlink": "hlink", "followedHyperlink": "folHlink",
}

// Scripts of the theme's supplemental fonts, by language.
var languageScripts = map[string]string{
	"ja": "Jpan", "ko": "Hang", "zh-cn": "Hans", "zh-sg": "Hans", "zh-tw": "Hant", "zh-hk": "Hant", "zh-mo": "Hant",
	"ar": "Arab", "fa": "Arab", "ur": "Arab", "he": "Hebr", "th": "Thai", "hi": "Deva", "bn": "Beng", "ta": "Taml",
}

func script(lang string) string {
	lang = strings.ToLower(lang)
	if s, ok := languageScripts[lang]; ok {
		return s
	}
	primary, _, _ := strings.Cut(lang, "-")
	return languageScripts[primary]
}

func (d *Document) loadTheme() *theme {
	th := &theme{colors: map[string]Color{}, fonts: map[string]string{}, mapped: map[string]string{}}
	for k, v := range themeSlots {
		th.mapped[k] = v
	}
	settings := d.secondary("settings", "settings")
	if m := child(settings, "clrSchemeMapping"); !m.IsZero() {
		for attrName, name := range map[string]string{"bg1": "background1", "t1": "text1", "bg2": "background2", "t2": "text2",
			"accent1": "accent1", "accent2": "accent2", "accent3": "accent3", "accent4": "accent4", "accent5": "accent5", "accent6": "accent6",
			"hyperlink": "hyperlink", "followedHyperlink": "followedHyperlink"} {
			if slot, ok := themeSlots[attrS(m, attrName)]; ok {
				th.mapped[name] = slot
			}
		}
	}
	var eastAsia, bidi string
	if l := child(settings, "themeFontLang"); !l.IsZero() {
		eastAsia, bidi = script(attrS(l, "eastAsia")), script(attrS(l, "bidi"))
	}
	p := d.related("theme")
	if p == nil {
		return th
	}
	doc, err := d.parse(p)
	if err != nil {
		d.once("docx.part-unreadable", p.Name(), err.Error())
		return th
	}
	elements := doc.Root().Child(nsA, "themeElements")
	for slot := range elements.Child(nsA, "clrScheme").Elements() {
		c := slot.FirstElement()
		var v string
		switch c.LocalName() {
		case "srgbClr":
			v, _ = c.Attr("", "val")
		case "sysClr":
			v, _ = c.Attr("", "lastClr")
		}
		if v != "" {
			th.colors[slot.LocalName()] = Color(strings.ToUpper(v))
		}
	}
	scheme := elements.Child(nsA, "fontScheme")
	for _, group := range []string{"major", "minor"} {
		font := scheme.Child(nsA, group+"Font")
		face := func(local string) string {
			v, _ := font.Child(nsA, local).Attr("", "typeface")
			return v
		}
		supplemental := func(script string) string {
			if script == "" {
				return ""
			}
			for f := range font.Elements() {
				if s, _ := f.Attr("", "script"); s == script && f.LocalName() == "font" {
					v, _ := f.Attr("", "typeface")
					return v
				}
			}
			return ""
		}
		th.fonts[group+"Ascii"], th.fonts[group+"HAnsi"] = face("latin"), face("latin")
		ea, cs := face("ea"), face("cs")
		if ea == "" {
			ea = supplemental(eastAsia)
		}
		if cs == "" {
			cs = supplemental(bidi)
		}
		th.fonts[group+"EastAsia"], th.fonts[group+"Bidi"] = ea, cs
	}
	return th
}

// font resolves a Font to a typeface name, "" if it names none.
func (th *theme) font(f Font) string {
	if t, ok := f.Theme.Get(); ok {
		if name := th.fonts[t]; name != "" {
			return name
		}
	}
	return f.Name.v
}

// color resolves a colour reference. A theme colour is taken from the theme,
// with its tint or shade applied; without a theme the saved value stands.
func (th *theme) color(c ColorRef) Color {
	base, ok := th.colors[th.mapped[c.Theme]]
	if !ok {
		if c.Value == Auto {
			return Auto
		}
		return Color(strings.ToUpper(string(c.Value)))
	}
	return tintShade(base, c.Tint, c.Shade)
}

// tintShade changes the luminance of a colour in the HSL model (ECMA-376 Part
// 1, 17.3.2.41).
func tintShade(c Color, tint, shade string) Color {
	factor := func(s string) (float64, bool) {
		v, err := strconv.ParseUint(s, 16, 8)
		return float64(v) / 255, err == nil && len(s) == 2
	}
	t, hasTint := factor(tint)
	s, hasShade := factor(shade)
	r, g, b, ok := c.RGB()
	if !ok || !hasTint && !hasShade {
		return c
	}
	h, sat, l := toHSL(float64(r)/255, float64(g)/255, float64(b)/255)
	if hasTint {
		l = float64(l*t) + (1 - t)
	}
	if hasShade {
		l = float64(l * s)
	}
	return fromHSL(h, sat, l)
}

func toHSL(r, g, b float64) (h, s, l float64) {
	hi, lo := max(r, g, b), min(r, g, b)
	l = (hi + lo) / 2
	d := hi - lo
	if d == 0 {
		return 0, 0, l
	}
	s = d / (1 - math.Abs(float64(2*l)-1))
	switch hi {
	case r:
		h = math.Mod((g-b)/d+6, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	return h, s, l
}

func fromHSL(h, s, l float64) Color {
	c := float64((1 - math.Abs(float64(2*l)-1)) * s)
	x := float64(c * (1 - math.Abs(math.Mod(h, 2)-1)))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 1:
		r, g = c, x
	case h < 2:
		r, g = x, c
	case h < 3:
		g, b = c, x
	case h < 4:
		g, b = x, c
	case h < 5:
		r, b = x, c
	default:
		r, b = c, x
	}
	const hex = "0123456789ABCDEF"
	var out [6]byte
	for i, v := range [3]float64{r, g, b} {
		n := int(math.Round(float64((v + m) * 255)))
		n = max(0, min(255, n))
		out[2*i], out[2*i+1] = hex[n>>4], hex[n&15]
	}
	return Color(out[:])
}
