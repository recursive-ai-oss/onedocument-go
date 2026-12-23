// Package csv reads and writes delimited text (CSV and TSV), types its fields
// as Excel does, and moves it to and from workbooks.
//
// From delimited text to a workbook and back. Writing keeps one worksheet, the
// first visible one, and the report says what else was left out.
//
//	wb, _, err := csv.ReadFile("data.csv")
//	if err != nil {
//		return err
//	}
//	if _, err := csv.WriteFile("copy.csv", wb); err != nil {
//		return err
//	}
//
// The syntax is that of RFC 4180, read tolerantly: records may end in CR LF,
// LF or CR, a quote inside an unquoted field is ordinary text, and what cannot
// be right is repaired and reported as a [diag.Defect].
//
// A [Reader] splits text into records and keeps every field as text. A
// [ValueParser] says what a field would be in a spreadsheet. A [Writer] writes
// records and, unless told otherwise, keeps text from being run as a formula.
// [Read] and [WriteSheet] convert whole files.
//
// Unlike encoding/csv in the standard library, this package detects the
// delimiter and the encoding, keeps empty lines, and never refuses a file for
// being irregular.
package csv
