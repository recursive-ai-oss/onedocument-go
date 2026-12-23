// Package biff reads and writes the binary workbooks of Excel 2 to 2003 (.xls), the
// record format of [MS-XLS] and its earlier versions.
//
// [Read] gives a [spreadsheet.Workbook], used like any other, with a report of
// what the workbook does not hold of the file. [NewReader] reads the records
// themselves. [Write] stores a workbook as BIFF8.
package biff
