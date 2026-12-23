package spreadsheet

import "recursiveai.org/go/onedocument/docprops"

// Properties returns the document properties of the workbook: title, author,
// custom properties and the rest. Changes to them are written with the
// workbook.
func (w *Workbook) Properties() (*docprops.Properties, error) {
	w.propsOnce.Do(func() {
		w.props, w.propsErr = docprops.FromPackage(w.pkg, docprops.WithLimits(w.lim))
	})
	return w.props, w.propsErr
}
