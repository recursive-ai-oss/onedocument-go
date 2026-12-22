package spreadsheet

import (
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// The theme lookup is kept here alone, to be replaced by the package that
// models themes.

// officeTheme is the colour scheme of the Office theme, in the order of the
// theme colour numbers of a spreadsheet: lt1, dk1, lt2, dk2, the accents and
// the hyperlinks.
var officeTheme = [12]uint32{0xFFFFFF, 0x000000, 0xE7E6E6, 0x44546A, 0x4472C4, 0xED7D31, 0xA5A5A5, 0xFFC000,
	0x5B9BD5, 0x70AD47, 0x0563C1, 0x954F72}

func (w *Workbook) themeColors() *[12]uint32 {
	w.themeOnce.Do(func() {
		w.theme = officeTheme
		part := w.relatedPart(relTheme)
		if part == nil {
			return
		}
		x, err := w.xml(part)
		if err != nil {
			w.defect("xlsx.theme-unreadable", diag.Dropped, part.Name(), err.Error())
			return
		}
		var scheme markup.Node
		for n := range x.root().Descendants() {
			if n.Is(nsDML, "clrScheme") {
				scheme = n
				break
			}
		}
		names := [12]string{"lt1", "dk1", "lt2", "dk2", "accent1", "accent2", "accent3", "accent4", "accent5",
			"accent6", "hlink", "folHlink"}
		for i, name := range names {
			c := scheme.Child(nsDML, name).FirstElement()
			value := attr(c, "val")
			if c.Is(nsDML, "sysClr") {
				value = attr(c, "lastClr")
			}
			if v, err := strconv.ParseUint(value, 16, 32); err == nil && len(value) == 6 {
				w.theme[i] = uint32(v)
			}
		}
	})
	return &w.theme
}
