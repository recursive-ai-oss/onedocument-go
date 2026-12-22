package drawing

import "strings"

// DefaultTheme returns a theme part for a new document: the colours of the
// usual Office scheme, Calibri fonts, and three plain styles of each kind. The
// bytes are the caller's to keep.
func DefaultTheme() []byte {
	var w xw
	w.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n")
	w.start("theme", "xmlns:a", Namespace, "name", "Office Theme")
	w.start("themeElements")

	w.start("clrScheme", "name", "Office")
	for i, hex := range strings.Fields("000000 FFFFFF 44546A E7E6E6 4472C4 ED7D31 A5A5A5 FFC000 5B9BD5 70AD47 0563C1 954F72") {
		w.start(slotNames[i])
		switch ThemeSlot(i) {
		case Dark1:
			w.leaf("sysClr", "val", "windowText", "lastClr", hex)
		case Light1:
			w.leaf("sysClr", "val", "window", "lastClr", hex)
		default:
			w.leaf("srgbClr", "val", hex)
		}
		w.end()
	}
	w.end()

	w.start("fontScheme", "name", "Office")
	for _, f := range [][2]string{{"majorFont", "Calibri Light"}, {"minorFont", "Calibri"}} {
		w.start(f[0])
		w.font("latin", Some(TextFont{Typeface: f[1]}))
		w.font("ea", Some(TextFont{}))
		w.font("cs", Some(TextFont{}))
		w.end()
	}
	w.end()

	// A format scheme needs at least three styles in each list.
	placeholder := Solid(ThemeColorRef(PlaceholderColor))
	w.start("fmtScheme", "name", "Office")
	w.start("fillStyleLst")
	for _, f := range []Fill{placeholder, Solid(ThemeColorRef(PlaceholderColor).With(OpTint, 60000)),
		Solid(ThemeColorRef(PlaceholderColor).With(OpShade, 80000))} {
		f.write(&w)
	}
	w.end()
	w.start("lnStyleLst")
	for _, width := range []EMU{6350, 12700, 19050} {
		w.line("ln", Line{Width: Some(width), Cap: Some("flat"), Compound: Some("sng"), Align: Some("ctr"),
			Fill: placeholder, Dash: Some("solid"), Join: Some("miter"), MiterLimit: Some(Percentage(800000))})
	}
	w.end()
	w.start("effectStyleLst")
	for range 3 {
		w.start("effectStyle")
		w.effects(Effects{Set: true})
		w.end()
	}
	w.end()
	w.start("bgFillStyleLst")
	for _, f := range []Fill{placeholder, Solid(ThemeColorRef(PlaceholderColor).With(OpTint, 95000)),
		Solid(ThemeColorRef(PlaceholderColor).With(OpShade, 63000))} {
		f.write(&w)
	}
	w.end()
	w.end()

	w.end()
	w.end()
	return []byte(w.String())
}

// ThemeContentType and ThemeRelationshipType identify a theme part.
const (
	ThemeContentType      = "application/vnd.openxmlformats-officedocument.theme+xml"
	ThemeRelationshipType = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme"
)
