package document

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
)

// Theme fonts and colours of the document theme (ECMA-376 Part 1, 17.3.2.6 and
// 17.3.2.26), through the mapping the settings give them.

type theme struct {
	styles         drawing.ThemeStyles
	mapping        drawing.ColorMap
	eastAsia, bidi string // the scripts of the supplemental fonts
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

// loadTheme reads the theme of the document; one without it has empty schemes.
func (d *Document) loadTheme() *theme {
	th := &theme{mapping: drawing.DefaultColorMap}
	settings := d.secondary("settings", "settings")
	if m := child(settings, "clrSchemeMapping"); !m.IsZero() {
		th.mapping = drawing.ParseColorMap(m)
	}
	if l := child(settings, "themeFontLang"); !l.IsZero() {
		th.eastAsia, th.bidi = script(attrS(l, "eastAsia")), script(attrS(l, "bidi"))
	}
	p := d.related("theme")
	if p == nil {
		return th
	}
	doc, err := d.parse(p)
	if err == nil {
		var t *drawing.Theme
		if t, err = drawing.ParseTheme(doc); err == nil {
			th.styles = t.Styles()
			return th
		}
	}
	d.once("docx.part-unreadable", p.Name(), err.Error())
	return th
}

// font resolves a Font to a typeface name, "" if it names none.
func (th *theme) font(f Font) string {
	if t, ok := f.Theme.Get(); ok {
		// Theme font names are "major" or "minor" and a range of characters.
		ref, script := "", ""
		switch {
		case strings.HasSuffix(t, "Ascii"), strings.HasSuffix(t, "HAnsi"):
			ref = "lt"
		case strings.HasSuffix(t, "EastAsia"):
			ref, script = "ea", th.eastAsia
		case strings.HasSuffix(t, "Bidi"):
			ref, script = "cs", th.bidi
		}
		switch {
		case ref == "":
		case strings.HasPrefix(t, "major"):
			ref = "+mj-" + ref
		case strings.HasPrefix(t, "minor"):
			ref = "+mn-" + ref
		}
		if name := th.styles.Fonts.Typeface(ref, script); strings.HasPrefix(ref, "+") && name != "" && name != ref {
			return name
		}
	}
	return f.Name.Value
}

// color resolves a colour reference. A theme colour is taken from the theme,
// with its tint or shade applied, the tint where it has both ([MS-OI29500],
// 17.3.2.6); without a theme the saved value stands.
func (th *theme) color(c ColorRef) Color {
	if rgb, ok := th.styles.Colors.DocumentThemeColor(c.Theme, th.mapping); ok {
		if v, err := strconv.ParseUint(c.Tint, 16, 8); err == nil {
			rgb = drawing.DocumentTint(rgb, uint8(v))
		} else if v, err := strconv.ParseUint(c.Shade, 16, 8); err == nil {
			rgb = drawing.DocumentShade(rgb, uint8(v))
		}
		return Color(rgb.Hex())
	}
	if c.Value == Auto {
		return Auto
	}
	return Color(strings.ToUpper(string(c.Value)))
}
