package spreadsheet

import "recursiveai.org/go/onedocument/drawing"

// DrawingResolver resolves the colours and styles of the shapes and charts of
// the workbook's drawings against its theme, or the Office theme for a
// workbook without a usable one. The result belongs to the caller.
func (w *Workbook) DrawingResolver() *drawing.Resolver {
	var theme drawing.ThemeStyles
	if colors := w.themeColors(); colors != nil {
		theme.Colors = *colors
	}
	if part := w.relatedPart(relTheme); part != nil {
		if x, err := w.xml(part); err == nil {
			if t, err := drawing.ParseTheme(x.doc); err == nil {
				theme = t.Styles()
			}
		}
	}
	return &drawing.Resolver{Theme: &theme}
}
