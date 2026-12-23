// Package spreadsheet reads, edits, creates and writes Excel workbooks in the
// Office Open XML formats: XLSX, XLSM, XLTX, XLTM and XLAM.
//
// Change a cell, recalculate and save. Close a workbook that OpenFile opened.
//
//	wb, err := spreadsheet.OpenFile("book.xlsx")
//	if err != nil {
//		return err
//	}
//	defer wb.Close()
//	wb.Sheet("Sales").Cell("B2").SetNumber(1200)
//	if _, err := wb.Recalculate(); err != nil {
//		return err
//	}
//	if err := wb.SaveFile("book.xlsx"); err != nil {
//		return err
//	}
//
// [Open] reads only what is needed to list the sheets. A sheet is parsed the
// first time it is used, its cells into a compact store and the rest of its
// markup into a tree that is kept as it was. Saving copies every part that was
// not changed byte for byte, and in a changed part keeps the elements and
// attributes this package does not know. Opening calculates
// nothing: the values stored with formulas stand until
// [Workbook.Recalculate] is called. [Workbook.Resolver] lets package calc
// evaluate formulas against a workbook.
//
// Rows of a sheet are read into structs and written from them with [ReadFile],
// [WriteFile], [RowsOf] and [Write]. The "col" tag of a field names its column
// and may fix its position and number format; [RowBinder] describes it.
//
// Pivot tables are read, made with [Sheet.AddPivotTable], changed with
// [PivotTable.SetLayout] and rebuilt from their sources with
// [Workbook.RefreshPivotTables]; their cells are ordinary cells of the sheet.
//
// Rows and columns are numbered from 1, as Excel numbers them. Methods that
// read a sheet return zero values when the sheet cannot be parsed; [Sheet.Err]
// says why, methods that change it return the error, and such a sheet is saved
// as it was.
//
// A [Workbook] may be read by several goroutines at once, but not while one of
// them changes it.
package spreadsheet
