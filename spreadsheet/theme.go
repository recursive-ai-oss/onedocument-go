package spreadsheet

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

// themeColors returns the colours of the workbook's theme, or those of the
// Office theme for a workbook without a usable one.
func (w *Workbook) themeColors() *drawing.ThemeColors {
	w.themeOnce.Do(func() {
		if part := w.relatedPart(relTheme); part != nil {
			x, err := w.xml(part)
			if err == nil {
				var t *drawing.Theme
				if t, err = drawing.ParseTheme(x.doc); err == nil {
					styles := t.Styles()
					w.theme = &styles.Colors
					return
				}
			}
			w.defect("xlsx.theme-unreadable", diag.Dropped, part.Name(), err.Error())
		}
		doc, err := markup.Parse(drawing.DefaultTheme())
		if err != nil {
			return
		}
		if t, err := drawing.ParseTheme(doc); err == nil {
			styles := t.Styles()
			w.theme = &styles.Colors
		}
	})
	return w.theme
}
