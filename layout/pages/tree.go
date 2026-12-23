package pages

import (
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
)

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
	Substitutions []layout.Substitution

	// InlineText holds the text of the text boxes set in the line, keyed by
	// the wp:inline element of their drawing. Each is placed as if the drawing
	// started at 0, 0.
	InlineText map[markup.Node]*Float

	// The blocks of the body with the page each starts on, for Pieces.
	starts []blockStart
	// The page, from 0, on which each paragraph starts, for PageLabel.
	paras map[markup.Node]int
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
	Width, Height layout.Length
	// Content is the room of the body: inside the margins and clear of header
	// and footer.
	Content layout.Rect
	// Columns are those of the section the page starts in.
	Columns []Column
	// Section is the index of that section.
	Section int
	// Regions are the stretches of the body that have one column setting, top
	// to bottom: more than one where a continuous section changes the columns
	// on the page (ECMA-376 Part 1, 17.6.4). The last reaches the bottom of
	// Content.
	Regions []Region

	// Header, Body and Footer are the lines of each story outside tables, in
	// reading order.
	Header, Body, Footer []*layout.Line
	// Footnotes and Endnotes are the lines of the notes on this page, without
	// the separators above them. NoteTables are the tables inside them.
	Footnotes, Endnotes []*layout.Line
	NoteTables          []*Table
	// Floats are the floating objects anchored on the page, in the order of
	// their anchors. Floating tables are among Tables, frames among the lines of
	// Body, and watermarks among Decorations.
	Floats []*Float
	// Tables are the parts of the body's tables on this page.
	Tables                     []*Table
	HeaderTables, FooterTables []*Table
	// Fills are the filled rectangles: shading, highlight, borders, rules and
	// underlines, in the order to paint them. Those that are not Over go under
	// the text.
	Fills       []layout.Fill
	Decorations []Decoration

	// printed is the page number that Printed writes.
	printed int
}

// Float is a floating object on a page: a picture, a shape or a text box.
type Float struct {
	// Rect is the box of the object, without its distances from the text.
	layout.Rect
	// Behind reports an object painted behind the text.
	Behind bool
	// ZOrder orders objects that overlap.
	ZOrder uint32
	// Lines and Tables are the text of a text box, and Fills what is painted
	// with it.
	Lines  []*layout.Line
	Tables []*Table
	Fills  []layout.Fill
	// Turn takes Lines, Tables and Fills to the page, where text runs down or
	// up the box (ECMA-376 Part 1, 20.1.10.83); its angle is 0 where they are
	// in page coordinates already.
	Turn layout.Turn
	// Node is the element of the object: a wp:anchor, or a VML shape.
	Node markup.Node

	// inText reports an object placed from the text, which moves with it.
	inText bool
	// apart reports an object that may not lie over another.
	apart bool
}

// Region is a stretch of the body of a page with one column setting.
type Region struct {
	Top, Bottom layout.Length
	Columns     []Column
}

// Column is one column of text.
type Column struct{ X, Width layout.Length }

// Table is the part of a table that is on one page.
type Table struct {
	layout.Rect
	// ColumnWidths are the widths of the grid columns.
	ColumnWidths []layout.Length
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
	layout.Rect
	Cells []*Cell
}

// Cell is a cell of a table. A cell that spans rows is in the row it starts
// in.
type Cell struct {
	// Column is the grid column the cell starts in.
	Column, ColumnSpan, RowSpan int
	layout.Rect
	Lines  []*layout.Line
	Tables []*Table
}

// DecorationKind says what a [Decoration] is.
type DecorationKind uint8

// The decorations.
const (
	LineNumber DecorationKind = iota + 1
	ColumnSeparator
	PageBorder
	Watermark
	NoteSeparator
	NoteContinuationSeparator
)

// String returns "lineNumber", "columnSeparator", "pageBorder", "watermark",
// "noteSeparator" or "noteContinuationSeparator".
func (k DecorationKind) String() string {
	switch k {
	case LineNumber:
		return "lineNumber"
	case ColumnSeparator:
		return "columnSeparator"
	case PageBorder:
		return "pageBorder"
	case Watermark:
		return "watermark"
	case NoteSeparator:
		return "noteSeparator"
	case NoteContinuationSeparator:
		return "noteContinuationSeparator"
	}
	return ""
}

// Decoration is what is drawn outside the flow of text.
type Decoration struct {
	Kind DecorationKind
	layout.Rect
	// Line holds the text of a line number or a watermark, nil for the rules.
	Line *layout.Line
}
