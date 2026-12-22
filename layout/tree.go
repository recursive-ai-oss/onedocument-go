package layout

import "recursiveai.org/go/onedocument/document"

// Result is a laid-out document. It is not changed after it is returned.
type Result struct {
	Pages []*Page
	// CompatibilityMode is the version of Word whose layout the document asks
	// for.
	CompatibilityMode int
	// Notes are the codes, sorted, of what layout left out or approximated.
	Notes []string
	// Substitutions are the families that were not found, sorted by the name
	// asked for.
	Substitutions []Substitution
}

// Page is one page.
type Page struct {
	// Number counts the pages from 1; Printed is the page number as it prints,
	// in the format of its section.
	Number  int
	Printed string
	// Blank marks a page inserted so that a section starts on an odd or even
	// page.
	Blank         bool
	Width, Height Length
	// Content is the room of the body: inside the margins and clear of header
	// and footer.
	Content Rect
	// Columns are those of the section the page starts in.
	Columns []Column
	// Section is the index of that section.
	Section int

	// Header, Body and Footer are the lines of each story outside tables, in
	// reading order.
	Header, Body, Footer []*Line
	// Tables are the parts of the body's tables on this page.
	Tables                     []*Table
	HeaderTables, FooterTables []*Table
	// Fills are the filled rectangles: shading, highlight, borders, rules and
	// underlines, in the order to paint them. Those that are not Over go under
	// the text.
	Fills       []Fill
	Decorations []Decoration
}

// Column is one column of text.
type Column struct{ X, Width Length }

// Fill is a filled rectangle.
type Fill struct {
	Rect
	// Color is RRGGBB.
	Color string
	// Over puts the rectangle over the text, as a strike-through is.
	Over bool
}

// Table is the part of a table that is on one page.
type Table struct {
	Rect
	// ColumnWidths are the widths of the grid columns.
	ColumnWidths []Length
	Rows         []*Row
	// Table is the table of the document.
	Table document.Table
}

// Row is a row of a table, or the part of one that is on the page.
type Row struct {
	// Index counts the rows of the document's table from 0.
	Index int
	// Repeated marks a header row printed again.
	Repeated bool
	Rect
	Cells []*Cell
}

// Cell is a cell of a table. A cell that spans rows is in the row it starts
// in.
type Cell struct {
	// Column is the grid column the cell starts in.
	Column, ColumnSpan, RowSpan int
	Rect
	Lines  []*Line
	Tables []*Table
}

// DecorationKind says what a [Decoration] is.
type DecorationKind uint8

// The decorations.
const (
	LineNumber DecorationKind = iota + 1
	ColumnSeparator
	PageBorder
)

// String returns "lineNumber", "columnSeparator" or "pageBorder".
func (k DecorationKind) String() string {
	switch k {
	case LineNumber:
		return "lineNumber"
	case ColumnSeparator:
		return "columnSeparator"
	case PageBorder:
		return "pageBorder"
	}
	return ""
}

// Decoration is what is drawn outside the flow of text.
type Decoration struct {
	Kind DecorationKind
	Rect
	// Line holds the text of a line number, nil for the rules.
	Line *Line
}
