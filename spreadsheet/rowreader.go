package spreadsheet

import "iter"

// RowReader reads the rows of one worksheet front to back, without holding
// them. [Sheet.Stream] returns one for a workbook in memory, and the streams of
// the binary formats return their own, so that code written against RowReader
// reads any of them.
type RowReader interface {
	// Next returns the next row the sheet stores, or io.EOF after the last
	// one. The row is reused: it is valid until the next call.
	Next() (*StreamRow, error)
	// Rows returns the rows that remain, each as [RowReader.Next] returns it.
	// An error is yielded once and ends the iteration.
	Rows() iter.Seq2[*StreamRow, error]
	// Dimension returns the range the file says the sheet uses, and false
	// when it says none.
	Dimension() (Range, bool)
	// Columns returns the settings of the columns that have any.
	Columns() []ColumnRun
	// NumberFormat returns the number format of a cell style: its identifier
	// and its code.
	NumberFormat(style int) (id int, code string)
	// Close releases the reader.
	Close() error
}

var _ RowReader = (*SheetReader)(nil)
