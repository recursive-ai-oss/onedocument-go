// Package xlsb reads and writes Excel binary workbooks (XLSB, [MS-XLSB]).
//
// [Read] turns a binary workbook into a [spreadsheet.Workbook], which is used
// and edited like any other, and [Write] stores a workbook in the binary
// format. Both return a report of what could not be carried over. A workbook
// read by this package and written back keeps the parts that were not changed
// byte for byte, and in a changed part keeps the records this package does not
// know.
//
// [OpenStream] reads rows one at a time without building a workbook, and
// [Reader], [Records] and [AppendRecord] work with the records themselves.
package xlsb
