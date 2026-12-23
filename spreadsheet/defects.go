package spreadsheet

import "recursiveai.org/go/onedocument/diag"

// WithDefects adds defects that were found before the workbook was built, such
// as by a reader of another format, to those [Workbook.Defects] returns.
func WithDefects(defects []diag.Defect) Option {
	return option(func(c *config) { c.defects = defects })
}
