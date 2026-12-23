package calc

import "strconv"

// Cell is the position of a cell: a sheet name and 1-based row and column.
// It is the place a formula is evaluated at. A formula that belongs to no
// grid, such as a template expression, uses the zero Cell, which counts as A1.
type Cell struct {
	Sheet       string
	Row, Column int
}

// Area is a rectangle of cells. Rows and columns are 1-based and inclusive,
// with Row1 <= Row2 and Column1 <= Column2. Whole rows and columns span the full
// width or height of the sheet.
type Area struct {
	// Book names another workbook and is empty for the formula's own.
	Book string
	// Sheet is the sheet. A resolver receives the name already filled in.
	Sheet                        string
	Row1, Column1, Row2, Column2 int
}

// Rows returns the number of rows.
func (a Area) Rows() int { return a.Row2 - a.Row1 + 1 }

// Columns returns the number of columns.
func (a Area) Columns() int { return a.Column2 - a.Column1 + 1 }

// Contains reports whether the cell at row and col lies in the area,
// regardless of sheet.
func (a Area) Contains(row, col int) bool {
	return row >= a.Row1 && row <= a.Row2 && col >= a.Column1 && col <= a.Column2
}

// String writes the area in A1 notation with its sheet, for messages.
func (a Area) String() string {
	s := a.Sheet
	if a.Book != "" {
		s = "[" + a.Book + "]" + s
	}
	if s != "" {
		s += "!"
	}
	switch {
	case a.Row1 == 1 && a.Row2 == MaxRows:
		return s + ColumnName(a.Column1) + ":" + ColumnName(a.Column2)
	case a.Column1 == 1 && a.Column2 == MaxColumns:
		return s + strconv.Itoa(a.Row1) + ":" + strconv.Itoa(a.Row2)
	}
	s += ColumnName(a.Column1) + strconv.Itoa(a.Row1)
	if a.Row1 != a.Row2 || a.Column1 != a.Column2 {
		s += ":" + ColumnName(a.Column2) + strconv.Itoa(a.Row2)
	}
	return s
}

// Resolver supplies the cells a formula reads. The values it returns are
// scalars: blank, number, text, logical or error.
//
// Everything else a workbook or a template can offer is an optional
// interface on the same value: [SheetResolver], [ExtentResolver],
// [NameResolver], [TableResolver], [SpillResolver], [PathResolver],
// [ExternalResolver] and [Observer], and for particular functions
// [FormulaResolver], [CellStyleResolver], [FileResolver], [InfoResolver],
// [PhoneticResolver], [PivotResolver], [ServiceResolver] and [LookupCacher].
// A reference that needs a missing one evaluates to an error value.
//
// A resolver used by several goroutines at once, as parallel recalculation
// does, must be safe for concurrent calls.
type Resolver interface {
	// Cell returns the value of one cell, blank when it holds nothing.
	Cell(c Cell) Value
	// Cells calls visit for every cell of the area that is not blank, row by
	// row and left to right, until visit returns false. It lets a large range
	// be read without a lookup per position.
	Cells(a Area, visit func(row, col int, v Value) bool)
}

// SheetResolver knows the sheets of the workbook.
type SheetResolver interface {
	// Sheets returns the sheet names in tab order. With it, a reference to a
	// sheet that does not exist is #REF!, and 3-D references such as
	// Jan:Mar!A1 work.
	Sheets() []string
}

// ExtentResolver bounds whole-row and whole-column references.
type ExtentResolver interface {
	// Extent returns the last row and column of the sheet that hold
	// anything. A whole-column reference used as an array then has that many
	// rows instead of the full height of a sheet.
	Extent(sheet string) (rows, cols int)
}

// Definition is what a defined name stands for.
type Definition struct {
	// Formula is the name's formula, for example Sheet1!$A$1:$B$9 or
	// LAMBDA(x,x*2). Relative references in it are written as if the formula
	// sat in A1, as files store them.
	Formula *Formula
	// Value is used when Formula is nil.
	Value Value
}

// NameResolver supplies defined names, including named lambdas.
type NameResolver interface {
	// Name looks a name up without regard to case. Sheet is the sheet prefix
	// written before the name, or "" for a plain name, which should be
	// searched on at.Sheet first and then in the workbook.
	Name(at Cell, sheet, name string) (Definition, bool)
}

// Table describes a table for structured references.
type Table struct {
	Name string
	// Range covers the whole table, header and totals rows included.
	Range Area
	// HeaderRows and TotalsRows are 0 or 1.
	HeaderRows, TotalsRows int
	// Columns holds the column names from left to right.
	Columns []string
}

// TableResolver supplies tables.
type TableResolver interface {
	// Table looks a table up by name without regard to case. The name is ""
	// for a reference written inside a table, such as [@Price]: the result is
	// then the table that contains at.
	Table(at Cell, name string) (Table, bool)
}

// SpillResolver knows the extent of spilled formulas, for A1#.
type SpillResolver interface {
	// Spill returns the block filled by the dynamic array formula at c, and
	// false when c does not anchor one.
	Spill(c Cell) (Area, bool)
}

// PathResolver supplies the member paths of the template dialect.
type PathResolver interface {
	// Path returns the value of a dotted path. A path through a collection
	// returns an array with one row per item, which operators and functions
	// then apply to element by element.
	Path(at Cell, parts []string) (Value, bool)
}

// ExternalResolver gives access to other workbooks. Without it every external
// reference is #REF!: nothing is ever fetched by this package.
type ExternalResolver interface {
	// External returns the resolver of the workbook written between the
	// brackets of a reference.
	External(book string) (Resolver, bool)
}

// Observer is told what an evaluation reads, so that a dependency graph can
// follow references that are only known at run time, such as those made by
// INDIRECT or OFFSET.
type Observer interface {
	// Read reports that the formula at consulted the cells of a.
	Read(at Cell, a Area)
	// Volatile reports that the formula at called a volatile function and
	// must be recalculated every time.
	Volatile(at Cell)
}

// noCells is the resolver of an evaluator that has none.
type noCells struct{}

func (noCells) Cell(Cell) Value                        { return Value{} }
func (noCells) Cells(Area, func(int, int, Value) bool) {}
