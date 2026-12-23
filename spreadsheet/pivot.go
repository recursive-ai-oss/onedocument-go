package spreadsheet

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Pivot tables (ECMA-376 Part 1, 18.10). A pivot table lies on a sheet and
// summarises the records of a cache, which holds a copy of the source data.
// The cells a table shows are ordinary cells of its sheet, written when it is
// created, changed or refreshed; opening a workbook never does either.

const (
	relPivotRecords     = nsRel + "/pivotCacheRecords"
	ctPivotRecords      = ctPrefix + "pivotCacheRecords+xml"
	ctSlicerCache       = "application/vnd.ms-excel.slicerCache+xml"
	nsX15Pivot          = "http://schemas.microsoft.com/office/spreadsheetml/2010/11/main"
	extPivotDataField   = "{E15A36E0-9728-4e99-A89B-3F7291B0FE68}"
	pivotPrevious       = 1048828 // baseItem of "the previous item"
	pivotNext           = 1048829
	pivotNoBaseItem     = 1048832
	pivotDataPseudo     = -2 // the field that stands for the data fields
	pivotValuesField    = 4294967294
	maxPivotCells       = 1 << 22 // cells one pivot table may show
	maxPivotSourceCells = 1 << 24
	maxPivotGroups      = 1 << 16
	maxPivotAxis        = 128     // fields on one axis
	maxPivotWork        = 1 << 28 // records times the totals each belongs to
)

// PivotFunction is how a data field or a subtotal summarises values. The zero
// value is the sum in a data field.
type PivotFunction string

// The summary functions, with the names files give them.
const (
	PivotSum       PivotFunction = "sum"
	PivotCount     PivotFunction = "count" // the values that are not blank
	PivotAverage   PivotFunction = "average"
	PivotMax       PivotFunction = "max"
	PivotMin       PivotFunction = "min"
	PivotProduct   PivotFunction = "product"
	PivotCountNums PivotFunction = "countNums" // the numbers
	PivotStdDev    PivotFunction = "stdDev"
	PivotStdDevP   PivotFunction = "stdDevp"
	PivotVar       PivotFunction = "var"
	PivotVarP      PivotFunction = "varp"
)

var pivotFunctionWords = map[PivotFunction]string{PivotSum: "Sum", PivotCount: "Count", PivotAverage: "Average",
	PivotMax: "Max", PivotMin: "Min", PivotProduct: "Product", PivotCountNums: "Count", PivotStdDev: "StdDev",
	PivotStdDevP: "StdDevp", PivotVar: "Var", PivotVarP: "Varp"}

// PivotShowAs is what a data field shows in place of its plain value. The zero
// value is the plain value.
type PivotShowAs string

// The "show values as" calculations. Those that compare items run along the
// base field of the data field.
const (
	ShowNormal                PivotShowAs = "normal"
	ShowDifference            PivotShowAs = "difference"
	ShowPercent               PivotShowAs = "percent"
	ShowPercentDifference     PivotShowAs = "percentDiff"
	ShowRunningTotal          PivotShowAs = "runTotal"
	ShowPercentOfRow          PivotShowAs = "percentOfRow"
	ShowPercentOfColumn       PivotShowAs = "percentOfCol"
	ShowPercentOfTotal        PivotShowAs = "percentOfTotal"
	ShowIndex                 PivotShowAs = "index"
	ShowPercentOfParent       PivotShowAs = "percentOfParent"
	ShowPercentOfParentRow    PivotShowAs = "percentOfParentRow"
	ShowPercentOfParentColumn PivotShowAs = "percentOfParentCol"
	ShowPercentRunningTotal   PivotShowAs = "percentOfRunningTotal"
	ShowRankAscending         PivotShowAs = "rankAscending"
	ShowRankDescending        PivotShowAs = "rankDescending"
)

// The base items that are not named after an item.
const (
	PivotPreviousItem = "(previous)"
	PivotNextItem     = "(next)"
)

// PivotForm is the report layout of a pivot table.
type PivotForm uint8

// The report layouts. Compact, the zero value, puts the row fields in one
// column; outline and tabular give each its own.
const (
	PivotCompact PivotForm = iota
	PivotOutline
	PivotTabular
)

// PivotSort is the order of the items of a field.
type PivotSort uint8

// The item orders. New items of a field in manual order go to the end.
const (
	PivotAscending PivotSort = iota
	PivotDescending
	PivotManual
)

// PivotFilter keeps the items of a field whose label or value passes a test.
type PivotFilter struct {
	// Type is the file's name for the test (ST_PivotFilterType): a caption
	// filter such as "captionBeginsWith", a value filter such as
	// "valueGreaterThan", or "count", "percent" and "sum" for the top or
	// bottom items. Filters relative to today are not applied.
	Type string
	// Value and Value2 are what the test compares with; for a top filter,
	// Value is the number, percentage or sum.
	Value, Value2 string
	// Data is the caption of the data field a value or top filter compares;
	// "" is the first.
	Data string
	// Bottom makes a top filter keep the smallest items.
	Bottom bool
}

// PivotField is a field on the row, column or page axis of a pivot table.
type PivotField struct {
	// Name is the name of the source column or group.
	Name string
	Sort PivotSort
	// SortByData sorts the items by the values of the data field with this
	// caption, in the direction of Sort, instead of by their labels.
	SortByData string
	// Hidden are the labels of items left out of the table.
	Hidden []string
	// Item is the one item a page field shows; "" is all of them.
	Item string
	// NoSubtotal leaves out the subtotals of the field's items; Subtotals
	// replaces the automatic subtotal with these functions.
	NoSubtotal bool
	Subtotals  []PivotFunction
	// SubtotalsBelow puts subtotals after the items they total rather than
	// beside their label. The tabular form always does.
	SubtotalsBelow bool
	// Filter filters the items by label or value.
	Filter *PivotFilter
}

// PivotData is a field of the data area.
type PivotData struct {
	// Field is the name of the source column or calculated field.
	Field    string
	Function PivotFunction
	// Name is the caption; "" is "Sum of Field" and the like.
	Name   string
	ShowAs PivotShowAs
	// BaseField and BaseItem are what the comparing calculations compare
	// along and with. BaseItem is a label, [PivotPreviousItem] or
	// [PivotNextItem].
	BaseField, BaseItem string
	// NumberFormat is the format code of the values; "" is General, or a
	// percentage for the percentage calculations.
	NumberFormat string
}

// PivotLayout is what a pivot table shows and how. The zero value shows
// nothing but has grand totals in compact form.
type PivotLayout struct {
	Rows, Columns, Pages []PivotField
	Data                 []PivotData
	// DataOnRows lists several data fields down the rows instead of across
	// the columns.
	DataOnRows bool
	Form       PivotForm
	// NoGrandTotalRow and NoGrandTotalColumn leave out the last row and
	// column of totals.
	NoGrandTotalRow, NoGrandTotalColumn bool
}

// PivotSource is where the records of a pivot table come from.
type PivotSource struct {
	// Kind is "worksheet", or "external", "consolidation" or "scenario",
	// which this package does not read.
	Kind string
	// Sheet and Range give a block of cells whose first row names the fields,
	// or Name a table or defined name.
	Sheet, Range, Name string
}

// PivotGroup groups the values of a field by date part or number range.
type PivotGroup struct {
	// Field is the source column.
	Field string
	// Name is the name of the grouped field; "" or Field groups the column in
	// place, and any other name adds a field, as "Years" beside months.
	Name string
	// By is "range" for numbers, or "years", "quarters", "months", "days",
	// "hours", "minutes" or "seconds" for dates.
	By string
	// Start, End and Interval bound number ranges, and Interval also groups
	// of days. Zero Start and End follow the data.
	Start, End, Interval float64
}

// CalculatedField is a field computed from the sums of other fields, or an
// item computed from other items of its field.
type CalculatedField struct {
	Name    string
	Formula string
}

// PivotOptions describes a new pivot table.
type PivotOptions struct {
	// Name is the name of the table; "" is "PivotTable1" and so on.
	Name   string
	Source PivotSource
	PivotLayout
	Groups           []PivotGroup
	CalculatedFields []CalculatedField
	// Style is a pivot table style; "" is "PivotStyleLight16".
	Style string
}

// PivotStatus says what a refresh did with a pivot table.
type PivotStatus uint8

// The outcomes of a refresh.
const (
	// PivotRefreshed: the cache and the table were rebuilt.
	PivotRefreshed PivotStatus = iota
	// PivotNotSupported: the source is external, a cube or a consolidation;
	// the table is left as it was.
	PivotNotSupported
	// PivotSourceInvalid: the source sheet, range, table or name is missing,
	// or a header of the source is empty; the table is left as it was.
	PivotSourceInvalid
)

// String returns "refreshed", "notSupported" or "sourceInvalid".
func (s PivotStatus) String() string {
	switch s {
	case PivotRefreshed:
		return "refreshed"
	case PivotNotSupported:
		return "notSupported"
	}
	return "sourceInvalid"
}

// PivotRefresh is the outcome of a refresh for one table.
type PivotRefresh struct {
	Table  *PivotTable
	Status PivotStatus
}

// PivotOverlapError reports a pivot table that would grow over cells that are
// filled, or over a table, a merged range or another pivot table. Nothing has
// been changed. It matches [diag.ErrInvalid].
type PivotOverlapError struct {
	Sheet, Table string
	// Range is what the pivot table needs.
	Range Range
}

func (e *PivotOverlapError) Error() string {
	return "spreadsheet: pivot table " + strconv.Quote(e.Table) + " needs " + e.Range.String() + " of sheet " +
		strconv.Quote(e.Sheet) + ", which is not free"
}

// Unwrap returns [diag.ErrInvalid].
func (e *PivotOverlapError) Unwrap() error { return diag.ErrInvalid }

type refreshConfig struct {
	by string
	at time.Time
}

// RefreshOption configures a refresh. A refresh records nothing about who ran
// it or when unless told, so that the same input gives the same bytes.
type RefreshOption interface{ applyRefresh(*refreshConfig) }

type refreshOption func(*refreshConfig)

func (o refreshOption) applyRefresh(c *refreshConfig) { o(c) }

// RefreshedBy records the name of who refreshed.
func RefreshedBy(name string) RefreshOption {
	return refreshOption(func(c *refreshConfig) { c.by = name })
}

// RefreshedAt records when the refresh happened.
func RefreshedAt(t time.Time) RefreshOption {
	return refreshOption(func(c *refreshConfig) { c.at = t })
}

// PivotTable is a pivot table of a worksheet.
type PivotTable struct {
	s    *Sheet
	part *opc.Part
}

// PivotTables returns the pivot tables of the sheet. One that is missing or
// cannot be read is reported as a defect and left out; one whose cache is
// missing or cannot be read is returned and reported. Each is reported once.
func (s *Sheet) PivotTables() []*PivotTable {
	if !s.ok() {
		return nil
	}
	var out []*PivotTable
	rels, err := s.part.Relationships()
	if err != nil {
		return nil
	}
	for rel := range rels.ByType(relType(s.wb.pkg, relPivotTable)) {
		part := rels.Part(rel)
		if part == nil {
			s.wb.defectOnce("xlsx.pivot-table-part-missing", s.part.Name(), rel.ID, "a pivot table is not there")
			continue
		}
		x, err := s.wb.xml(part)
		if err != nil || !x.root().Is(nsMain, "pivotTableDefinition") {
			s.wb.defectOnce("xlsx.pivot-table-unreadable", part.Name(), "", "a pivot table cannot be read")
			continue
		}
		t := &PivotTable{s, part}
		t.checkCache()
		out = append(out, t)
	}
	return out
}

// root returns the definition of the table as it is now.
func (p *PivotTable) root() markup.Node {
	x, err := p.s.wb.xml(p.part)
	if err != nil {
		return markup.Node{}
	}
	return x.root()
}

// Node returns the definition of the table as it is stored. It is a copy:
// changes to it are not saved.
func (p *PivotTable) Node() markup.Node { return p.root() }

// Name returns the name of the table.
func (p *PivotTable) Name() string { return attr(p.root(), "name") }

// Sheet returns the sheet the table is on.
func (p *PivotTable) Sheet() *Sheet { return p.s }

// Location returns the cells of the table, without its page fields.
func (p *PivotTable) Location() Range {
	g, _ := ParseRange(attr(p.root().Child(nsMain, "location"), "ref"))
	return g
}

// checkCache reports a table whose cache cannot be had.
func (p *PivotTable) checkCache() {
	part := p.cachePart()
	if part == nil {
		p.s.wb.defectOnce("xlsx.pivot-cache-part-missing", p.part.Name(), "", "the cache of a pivot table is not there")
		return
	}
	if x, err := p.s.wb.xml(part); err != nil || !x.root().Is(nsMain, "pivotCacheDefinition") {
		p.s.wb.defectOnce("xlsx.pivot-cache-unreadable", part.Name(), "", "a pivot cache cannot be read")
	}
}

// cache returns the definition part of the table's cache, or nil.
func (p *PivotTable) cachePart() *opc.Part {
	rels, err := p.part.Relationships()
	if err != nil {
		return nil
	}
	rel, ok := rels.First(relType(p.s.wb.pkg, relPivotCache))
	if !ok {
		return nil
	}
	return rels.Part(rel)
}

// Source returns where the records of the table come from.
func (p *PivotTable) Source() PivotSource {
	part := p.cachePart()
	if part == nil {
		return PivotSource{}
	}
	x, err := p.s.wb.xml(part)
	if err != nil {
		return PivotSource{}
	}
	return pivotSourceOf(x.root())
}

func pivotSourceOf(definition markup.Node) PivotSource {
	src := definition.Child(nsMain, "cacheSource")
	ws := src.Child(nsMain, "worksheetSource")
	return PivotSource{Kind: attr(src, "type"), Sheet: attr(ws, "sheet"), Range: attr(ws, "ref"), Name: attr(ws, "name")}
}

// Fields returns the names of the fields of the table's cache: the source
// columns, then calculated and grouped fields.
func (p *PivotTable) Fields() []string {
	part := p.cachePart()
	if part == nil {
		return nil
	}
	x, err := p.s.wb.xml(part)
	if err != nil {
		return nil
	}
	var out []string
	for f := range x.root().Child(nsMain, "cacheFields").Elements() {
		if f.Is(nsMain, "cacheField") {
			out = append(out, attr(f, "name"))
		}
	}
	return out
}

// PivotTables returns the pivot tables of every sheet, in sheet order.
func (w *Workbook) PivotTables() []*PivotTable {
	var out []*PivotTable
	for _, s := range w.sheets {
		if s.kind == Worksheet {
			out = append(out, s.PivotTables()...)
		}
	}
	return out
}

func pivotInvalid(msg string) error { return invalid("xlsx.pivot-table", msg) }

func equalFold(list []string, s string) int {
	return slices.IndexFunc(list, func(o string) bool { return strings.EqualFold(o, s) })
}
