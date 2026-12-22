package drawing

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// TextFont names a typeface. A typeface such as "+mj-lt" refers to the theme's
// fonts; see [FontScheme.Typeface].
type TextFont struct {
	Typeface    string
	Panose      string
	PitchFamily Opt[int]
	Charset     Opt[int]
}

func textFont(n markup.Node) Opt[TextFont] {
	if n.IsZero() {
		return Opt[TextFont]{}
	}
	return Some(TextFont{attr(n, "typeface"), attr(n, "panose"), intAttr(n, "pitchFamily"), intAttr(n, "charset")})
}

func (w *xw) font(name string, f Opt[TextFont]) {
	if !f.Set {
		return
	}
	// The typeface attribute is written even when empty.
	w.start(name)
	w.attr("typeface", f.Value.Typeface)
	if f.Value.Panose != "" {
		w.attr("panose", f.Value.Panose)
	}
	if f.Value.PitchFamily.Set {
		w.attr("pitchFamily", itoa(f.Value.PitchFamily.Value))
	}
	if f.Value.Charset.Set {
		w.attr("charset", itoa(f.Value.Charset.Value))
	}
	w.end()
}

// ScriptFont is the typeface a theme uses for one writing system.
type ScriptFont struct {
	Script   string // ISO 15924, such as "Jpan"
	Typeface string
}

// FontCollection is the major (headings) or minor (body) fonts of a theme.
type FontCollection struct {
	Latin, EastAsian, ComplexScript TextFont
	Scripts                         []ScriptFont
}

// Script returns the typeface of a writing system, or "".
func (c FontCollection) Script(script string) string {
	for _, f := range c.Scripts {
		if f.Script == script {
			return f.Typeface
		}
	}
	return ""
}

// FontScheme is the font scheme of a theme.
type FontScheme struct {
	Name         string
	Major, Minor FontCollection
}

// Typeface resolves a theme reference "+mj-lt", "+mn-ea", "+mj-cs" and so on,
// and returns every other name unchanged. script is the ISO 15924 writing
// system of the text ("Jpan", "Arab", …) and is used where the theme leaves
// the East Asian or complex script typeface empty; it may be "".
func (s FontScheme) Typeface(name, script string) string {
	rest, ok := strings.CutPrefix(name, "+")
	if !ok {
		return name
	}
	which, kind, _ := strings.Cut(rest, "-")
	var c FontCollection
	switch which {
	case "mj":
		c = s.Major
	case "mn":
		c = s.Minor
	default:
		return name
	}
	switch kind {
	case "lt":
		return c.Latin.Typeface
	case "ea":
		if c.EastAsian.Typeface == "" {
			return c.Script(script)
		}
		return c.EastAsian.Typeface
	case "cs":
		if c.ComplexScript.Typeface == "" {
			return c.Script(script)
		}
		return c.ComplexScript.Typeface
	}
	return name
}

// FormatScheme holds the fill, line, effect and background styles of a theme,
// which shape styles refer to by index.
type FormatScheme struct {
	Name        string
	Fills       []Fill
	Lines       []Line
	Effects     []Effects
	Backgrounds []Fill
	// Scenes and Shapes3D are the three-dimensional properties of the effect
	// styles, in step with Effects.
	Scenes   []Opt[Scene3D]
	Shapes3D []Opt[Shape3D]
}

// Fill returns the fill that an idx of a:fillRef or p:bgRef refers to: 1 to
// 999 count the fill styles, 1001 and up the background styles. Other indexes,
// and indexes past the end of a list, give [NoFill].
func (f *FormatScheme) Fill(idx int) Fill {
	list, i := f.Fills, idx-1
	if idx >= 1001 {
		list, i = f.Backgrounds, idx-1001
	}
	if i >= 0 && i < len(list) {
		return list[i]
	}
	return Fill{Kind: NoFill}
}

// Line returns the line style of an idx of a:lnRef, counted from 1. Index 0 or
// one past the end gives a line that is not drawn.
func (f *FormatScheme) Line(idx int) Line {
	if idx >= 1 && idx <= len(f.Lines) {
		return f.Lines[idx-1]
	}
	return Line{Fill: Fill{Kind: NoFill}}
}

// Effect returns the effects of an idx of a:effectRef, counted from 1.
func (f *FormatScheme) Effect(idx int) Effects {
	if idx >= 1 && idx <= len(f.Effects) {
		return f.Effects[idx-1]
	}
	return Effects{Set: true}
}

// ThemeStyles is what a theme defines: colours, fonts and styles.
type ThemeStyles struct {
	Colors ThemeColors
	Fonts  FontScheme
	Format FormatScheme
}

// Theme styles and script fonts beyond these are not read.
const (
	maxThemeStyles = 1000
	maxScriptFonts = 1000
)

var styleLists = [...]string{"fillStyleLst", "lnStyleLst", "effectStyleLst", "bgFillStyleLst"}

// overlay replaces the schemes that the children of n give: the content of
// a:themeElements or of a:themeOverride.
func (s *ThemeStyles) overlay(n markup.Node) {
	if cs := dml(n, "clrScheme"); !cs.IsZero() {
		s.Colors = ThemeColors{Name: attr(cs, "name")}
		for c := range cs.Elements() {
			if i := slices.Index(slotNames, dmlName(c)); i >= 0 {
				s.Colors.Colors[i] = colorIn(c)
			}
		}
	}
	if fs := dml(n, "fontScheme"); !fs.IsZero() {
		s.Fonts = FontScheme{Name: attr(fs, "name"), Major: fontCollection(dml(fs, "majorFont")),
			Minor: fontCollection(dml(fs, "minorFont"))}
	}
	if fm := dml(n, "fmtScheme"); !fm.IsZero() {
		s.Format = FormatScheme{Name: attr(fm, "name")}
		for li, list := range styleLists {
			i := 0
			for c := range consumer.Children(dml(fm, list)) {
				if i++; i > maxThemeStyles {
					break
				}
				switch li {
				case 0, 3:
					f := ParseFill(c)
					if f.Picture != nil {
						f.Picture.FromTheme = true
					}
					if li == 0 {
						s.Format.Fills = append(s.Format.Fills, f)
					} else {
						s.Format.Backgrounds = append(s.Format.Backgrounds, f)
					}
				case 1:
					s.Format.Lines = append(s.Format.Lines, ParseLine(c))
				case 2:
					s.Format.Effects = append(s.Format.Effects, effectsIn(c))
					scene, ok := ParseScene3D(dml(c, "scene3d"))
					s.Format.Scenes = append(s.Format.Scenes, Opt[Scene3D]{scene, ok})
					sp, ok := ParseShape3D(dml(c, "sp3d"))
					s.Format.Shapes3D = append(s.Format.Shapes3D, Opt[Shape3D]{sp, ok})
				}
			}
		}
	}
}

func fontCollection(n markup.Node) FontCollection {
	c := FontCollection{
		Latin: textFont(dml(n, "latin")).Value, EastAsian: textFont(dml(n, "ea")).Value,
		ComplexScript: textFont(dml(n, "cs")).Value,
	}
	for f := range n.Elements() {
		if dmlName(f) == "font" && len(c.Scripts) < maxScriptFonts {
			c.Scripts = append(c.Scripts, ScriptFont{attr(f, "script"), attr(f, "typeface")})
		}
	}
	return c
}

// Theme is a view of a theme part, root element a:theme, or of a theme
// override part, a:themeOverride.
type Theme struct {
	elements markup.Node // a:themeElements or a:themeOverride
}

// ParseTheme returns the theme view of a parsed part.
func ParseTheme(doc *markup.Document) (*Theme, error) {
	root := doc.Root()
	switch dmlName(root) {
	case "theme":
		if e := dml(root, "themeElements"); !e.IsZero() {
			return &Theme{e}, nil
		}
	case "themeOverride":
		return &Theme{root}, nil
	}
	return nil, diag.NewError(diag.ErrFormat, "drawing.not-a-theme", diag.Location{}, "the part is not a DrawingML theme")
}

// Styles returns what the theme says, as it is now.
func (t *Theme) Styles() ThemeStyles {
	var s ThemeStyles
	s.overlay(t.elements)
	return s
}

// Override returns base with the schemes that this theme gives in their
// place, as a theme override part applies to a slide or chart.
func (t *Theme) Override(base ThemeStyles) ThemeStyles {
	base.overlay(t.elements)
	return base
}

var themeSlots = slots{"clrScheme", "fontScheme", "fmtScheme"}

func (t *Theme) scheme(i int) (markup.Node, error) {
	n := dml(t.elements, themeSlots[i])
	if n.IsZero() {
		return n, errNoNode
	}
	return n, nil
}

// SetColor replaces the colour of a slot. The theme must have a colour scheme.
func (t *Theme) SetColor(s ThemeSlot, c Color) error {
	cs, err := t.scheme(0)
	if err != nil {
		return err
	}
	if int(s) >= len(slotNames) || !c.IsSet() {
		return diag.NewError(diag.ErrInvalid, "drawing.invalid-color", diag.Location{}, "a theme slot needs a colour")
	}
	name := slotNames[s]
	return slots(slotNames).replace(cs, int(s), "<a:"+name+">"+c.XML()+"</a:"+name+">")
}

// Name returns the name of the theme, "" when it has none.
func (t *Theme) Name() string {
	if dmlName(t.elements) == "themeElements" {
		return attr(t.elements.Parent(), "name")
	}
	return attr(t.elements, "name")
}

// SetColorSchemeName renames the colour scheme.
func (t *Theme) SetColorSchemeName(name string) error {
	cs, err := t.scheme(0)
	if err != nil {
		return err
	}
	return cs.SetAttr("", "name", name)
}

var fontSlots = slots{"latin", "ea", "cs", "font"}

func (t *Theme) fontCollection(major bool) (markup.Node, error) {
	fs, err := t.scheme(1)
	if err != nil {
		return fs, err
	}
	name := "minorFont"
	if major {
		name = "majorFont"
	}
	c := dml(fs, name)
	if c.IsZero() {
		return c, errNoNode
	}
	return c, nil
}

// SetFonts replaces the Latin, East Asian and complex script typefaces of the
// major or minor fonts.
func (t *Theme) SetFonts(major bool, latin, eastAsian, complexScript TextFont) error {
	c, err := t.fontCollection(major)
	if err != nil {
		return err
	}
	for i, f := range []TextFont{latin, eastAsian, complexScript} {
		var w xw
		w.font(fontSlots[i], Some(f))
		if err := fontSlots.replace(c, i, w.String()); err != nil {
			return err
		}
	}
	return nil
}

// SetScriptFont sets the typeface of one writing system, adding the entry when
// there is none; an empty typeface removes it.
func (t *Theme) SetScriptFont(major bool, script, typeface string) error {
	c, err := t.fontCollection(major)
	if err != nil {
		return err
	}
	for f := range c.Elements() {
		if dmlName(f) == "font" && attr(f, "script") == script {
			if typeface == "" {
				return f.Remove()
			}
			return f.SetAttr("", "typeface", typeface)
		}
	}
	if typeface == "" {
		return nil
	}
	var w xw
	w.leaf("font", "script", script, "typeface", typeface)
	frag := declared(c, w.String())
	if ext := dml(c, "extLst"); !ext.IsZero() {
		_, err = ext.InsertXMLBefore(frag)
	} else {
		_, err = c.AppendXML(frag)
	}
	return err
}

// setStyle replaces entry idx, counted from 0, of a style list.
func (t *Theme) setStyle(list, idx int, frag string) error {
	fm, err := t.scheme(2)
	if err != nil {
		return err
	}
	i := 0
	for c := range dml(fm, styleLists[list]).Elements() {
		if i == idx {
			_, err := c.ReplaceXML(declared(c.Parent(), frag))
			return err
		}
		i++
	}
	return errNoNode
}

// SetFillStyle replaces the fill style at index i, counted from 0.
func (t *Theme) SetFillStyle(i int, f Fill) error { return t.setStyle(0, i, f.XML()) }

// SetLineStyle replaces the line style at index i.
func (t *Theme) SetLineStyle(i int, l Line) error { return t.setStyle(1, i, l.XML()) }

// SetEffectStyle replaces the effects of the style at index i; its
// three-dimensional properties stay.
func (t *Theme) SetEffectStyle(i int, e Effects) error {
	fm, err := t.scheme(2)
	if err != nil {
		return err
	}
	e.Set = true
	n := 0
	for c := range dml(fm, styleLists[2]).Elements() {
		if n == i {
			return slots{"effectLst effectDag", "scene3d", "sp3d"}.replace(c, 0, e.XML())
		}
		n++
	}
	return errNoNode
}

// SetBackgroundStyle replaces the background fill style at index i.
func (t *Theme) SetBackgroundStyle(i int, f Fill) error { return t.setStyle(3, i, f.XML()) }
