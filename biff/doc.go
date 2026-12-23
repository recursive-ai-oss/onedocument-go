// Package biff reads and writes the binary workbooks of Excel 2 to 2003 (.xls), the
// record format of [MS-XLS] and its earlier versions.
//
// Reading an old workbook and saving it as XLSX. The report must be looked at:
// charts and pivot tables are among what is not read. Opening does not
// recalculate.
//
//	wb, report, err := biff.ReadFile("old.xls")
//	if err != nil {
//		return err
//	}
//	fmt.Println(report.Losses())
//	if err := wb.SaveFile("new.xlsx"); err != nil {
//		return err
//	}
//
// [Read] gives a [spreadsheet.Workbook], used like any other, with a report of
// what the workbook does not hold of the file. [NewReader] reads the records
// themselves. [Write] stores a workbook as BIFF8.
package biff
