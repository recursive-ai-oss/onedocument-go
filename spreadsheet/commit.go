package spreadsheet

// Commit brings the parts of [Workbook.Package] wholly up to date with the
// edits made so far, including what is otherwise only done when writing, such
// as the stated extent of a changed sheet. Writing and saving commit by
// themselves.
func (w *Workbook) Commit() error { return w.prepare() }
