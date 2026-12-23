package drawing

import (
	"slices"
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

// ThemeSlot is one of the twelve colours of a theme's colour scheme.
type ThemeSlot uint8

// The slots, in the order a:clrScheme writes them.
const (
	Dark1 ThemeSlot = iota
	Light1
	Dark2
	Light2
	Accent1
	Accent2
	Accent3
	Accent4
	Accent5
	Accent6
	HyperlinkColor
	FollowedHyperlinkColor
)

var slotNames = []string{"dk1", "lt1", "dk2", "lt2", "accent1", "accent2", "accent3", "accent4",
	"accent5", "accent6", "hlink", "folHlink"}

// String returns the element name of the slot, such as "dk1".
func (s ThemeSlot) String() string {
	if int(s) < len(slotNames) {
		return slotNames[s]
	}
	return "slot(" + strconv.Itoa(int(s)) + ")"
}

// ThemeColors is the colour scheme of a theme.
type ThemeColors struct {
	Name   string
	Colors [12]Color // indexed by ThemeSlot
}

// RGB returns the colour of a slot without transparency. It reports false when
// the theme does not give it.
func (t *ThemeColors) RGB(s ThemeSlot) (RGB, bool) {
	if t == nil || int(s) >= len(t.Colors) {
		return RGB{}, false
	}
	v, ok := t.Colors[s].resolve(ColorContext{}, 0)
	return RGB{to255(v.r), to255(v.g), to255(v.b)}, ok
}

// MappedColor names one of the twelve colours a document refers to, which its
// colour map assigns to theme slots.
type MappedColor uint8

// The mapped colours, in the order of the attributes of a:clrMap.
const (
	Background1 MappedColor = iota
	Text1
	Background2
	Text2
	MappedAccent1
	MappedAccent2
	MappedAccent3
	MappedAccent4
	MappedAccent5
	MappedAccent6
	MappedHyperlink
	MappedFollowedHyperlink
)

var (
	mapNames = []string{"bg1", "tx1", "bg2", "tx2", "accent1", "accent2", "accent3", "accent4", "accent5",
		"accent6", "hlink", "folHlink"}
	// The attributes of w:clrSchemeMapping and their values.
	wordMapNames = []string{"bg1", "t1", "bg2", "t2", "accent1", "accent2", "accent3", "accent4", "accent5",
		"accent6", "hyperlink", "followedHyperlink"}
	wordSlotNames = []string{"dark1", "light1", "dark2", "light2", "accent1", "accent2", "accent3", "accent4",
		"accent5", "accent6", "hyperlink", "followedHyperlink"}
)

// ColorMap assigns a theme slot to each mapped colour. The zero value maps
// everything to Dark1; start from [DefaultColorMap].
type ColorMap [12]ThemeSlot

// DefaultColorMap is the usual map: background 1 is light 1, text 1 is dark 1,
// background 2 is light 2, text 2 is dark 2, and the rest are themselves.
var DefaultColorMap = ColorMap{Light1, Dark1, Light2, Dark2, Accent1, Accent2, Accent3, Accent4, Accent5,
	Accent6, HyperlinkColor, FollowedHyperlinkColor}

// Slot returns the theme slot that a scheme colour name stands for: a mapped
// name ("tx1", "accent2") goes through the map, and "dk1", "lt1", "dk2" and
// "lt2" name their slot directly. It reports false for other names, "phClr"
// included.
func (m ColorMap) Slot(name string) (ThemeSlot, bool) {
	if i := slices.Index(mapNames, name); i >= 0 {
		return m[i], true
	}
	i := slices.Index(slotNames[:4], name)
	return ThemeSlot(max(i, 0)), i >= 0
}

// ParseColorMap reads a colour map element: a:clrMap, p:clrMap,
// a:overrideClrMapping, or w:clrSchemeMapping of the word processing settings.
// Attributes that are missing keep their default.
func ParseColorMap(n markup.Node) ColorMap {
	m := DefaultColorMap
	if n.Name().Space == wordNamespace {
		for i, name := range wordMapNames {
			v, _ := n.Attr(wordNamespace, name)
			if s := slices.Index(wordSlotNames, v); s >= 0 {
				m[i] = ThemeSlot(s)
			}
		}
		return m
	}
	for i, name := range mapNames {
		if s := slices.Index(slotNames, attr(n, name)); s >= 0 {
			m[i] = ThemeSlot(s)
		}
	}
	return m
}

const wordNamespace = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

// ColorMapOverride reads an element holding a:masterClrMapping or
// a:overrideClrMapping, such as p:clrMapOvr. It reports false when the
// inherited map applies.
func ColorMapOverride(n markup.Node) (ColorMap, bool) {
	o := dml(n, "overrideClrMapping")
	if o.IsZero() {
		return DefaultColorMap, false
	}
	return ParseColorMap(o), true
}

// Attrs returns the map as the attributes of a:clrMap: name and value pairs.
func (m ColorMap) Attrs() [][2]string {
	out := make([][2]string, len(mapNames))
	for i, name := range mapNames {
		out[i] = [2]string{name, m[i].String()}
	}
	return out
}

// SetColorMap writes the map to the attributes of a:clrMap or
// a:overrideClrMapping.
func SetColorMap(n markup.Node, m ColorMap) error {
	if n.IsZero() {
		return errNoNode
	}
	for _, a := range m.Attrs() {
		if err := n.SetAttr("", a[0], a[1]); err != nil {
			return err
		}
	}
	return nil
}

// SheetThemeColor returns the colour of a spreadsheet's theme="index"
// attribute, before its tint. The indexes 0 to 3 are light 1, dark 1, light 2
// and dark 2, which is not the order of the scheme: Excel writes text on a
// background as theme 1 on theme 0.
func (t *ThemeColors) SheetThemeColor(index int) (RGB, bool) {
	if index < 0 || index >= 12 {
		return RGB{}, false
	}
	s := ThemeSlot(index)
	if index < 4 {
		s = ThemeSlot(index ^ 1)
	}
	return t.RGB(s)
}

// DocumentThemeColor returns the colour of a word processing w:themeColor value
// ("accent1", "dark2", "text1", "background1", …) before its tint or shade.
// ECMA-376 Part 1, 17.18.97.
func (t *ThemeColors) DocumentThemeColor(name string, m ColorMap) (RGB, bool) {
	if i := slices.Index([]string{"background1", "text1", "background2", "text2"}, name); i >= 0 {
		return t.RGB(m[i])
	}
	i := slices.Index(wordSlotNames, name)
	switch {
	case i < 0:
		return RGB{}, false
	case i < 4:
		return t.RGB(ThemeSlot(i))
	}
	return t.RGB(m[i])
}
