# Spreadsheets

Package `spreadsheet` reads, edits and writes Excel workbooks. Rows and columns
are numbered from 1.

## Cells

```go
wb, err := spreadsheet.OpenFile("book.xlsx")
if err != nil {
	return err
}
defer wb.Close()
sheet := wb.Sheet("Sales")
if sheet == nil {
	return errors.New("no sheet of that name")
}
for c := range sheet.Cells() {
	fmt.Println(c.Address(), c.DisplayText())
}
if err := sheet.Err(); err != nil {
	return err
}
sheet.Cell("B2").SetNumber(1200)
if err := wb.SaveFile("book.xlsx"); err != nil {
	return err
}
```

- A sheet is parsed when it is first used. One that cannot be parsed reads as
  empty, so check `Sheet.Err`.
- `Cell.DisplayText` is what Excel shows; `Cell.Number` and `Cell.Text` give the
  stored value. `Cell.Number`, `Bool` and `Date` report false for a cell of
  another kind, as `Value().AsText` does for one that holds no text.
- `Workbook.Sheet` returns nil for a name the workbook does not have; every
  call on it or its cells that can fail says so.
- A workbook is safe for concurrent reads, not while it is changed.

## Number formats

A number format is the code Excel shows under "Custom". `RestyleRange` sets it
on every cell of a range, empty ones included, and keeps the rest of each
cell's look:

```go
wb := spreadsheet.New()
sheet := wb.SheetAt(0)
sheet.Cell("B2").SetNumber(1234.5)
prices, err := spreadsheet.ParseRange("B2:B100")
if err != nil {
	return err
}
if err := sheet.RestyleRange(prices, func(st *spreadsheet.Style) {
	st.NumberFormat = "#,##0.00"
}); err != nil {
	return err
}
fmt.Println(sheet.Cell("B2").DisplayText()) // 1,234.50
```

For a whole column or row, give `Sheet.Column(n)` or `Sheet.Row(n)` a style
with `SetStyle`.

## Reading and writing large sheets

`Sheet.Stream` holds one row at a time, so memory does not grow with the sheet:

```go
wb, err := spreadsheet.OpenFile("book.xlsx")
if err != nil {
	return err
}
defer wb.Close()
rows, err := wb.Sheet("Sales").Stream()
if err != nil {
	return err
}
defer rows.Close()
for row, err := range rows.Rows() {
	if err != nil {
		return err
	}
	for _, c := range row.Cells {
		fmt.Println(c.Ref(), c.Text(), c.Number)
	}
}
```

Rows and cells come in the order the file stores them. `xlsb.OpenStreamFile`
does the same for binary workbooks.

Writing streams too. Rows are given in order and cannot be changed afterwards,
and the file replaces an old one only when it is complete:

```go
err := spreadsheet.WriteStreamFile("large.xlsx", func(sw *spreadsheet.StreamWriter) error {
	sheet, err := sw.NewSheet("Numbers", spreadsheet.SheetOptions{FreezeRows: 1})
	if err != nil {
		return err
	}
	if err := sheet.WriteRow("N", "Square"); err != nil {
		return err
	}
	for n := range 1000 {
		if err := sheet.WriteRow(n, n*n); err != nil {
			return err
		}
	}
	return nil
})
if err != nil {
	return err
}
```

## Structs

The first row holds the column names. The `col` tag names a column and may set
its number format; `col:"-"` leaves a field out. `spreadsheet.RowBinder` has
the full rules.

```go
type Order struct {
	ID    int     `col:"Order ID"`
	Total float64 `col:",format=#,##0.00"`
}
if err := spreadsheet.WriteFile("orders.xlsx", []Order{{7, 1200.5}, {8, 42}}); err != nil {
	return err
}
orders, err := spreadsheet.ReadFile[Order]("orders.xlsx")
if err != nil {
	return err
}
fmt.Println(orders)
```

`RowsOf` iterates over the rows of an opened workbook, and `AddRows` writes them
to a stream.

## Calculation

Opening a workbook calculates nothing: the values stored with formulas stand
until you call `Recalculate`. A value you change does not change the formulas
that depend on it until then.
A formula that has no stored value is computed when the workbook is shown or
exported, without changing it; see [rendering](rendering.md).

```go
wb := spreadsheet.New()
sheet := wb.SheetAt(0)
sheet.Cell("A1").SetNumber(1200)
sheet.Cell("A2").SetNumber(800)
sheet.Cell("B1").SetFormula("SUM(A1:A2)")
if _, err := wb.Recalculate(); err != nil {
	return err
}
v, _ := sheet.Cell("B1").Number()
fmt.Println(v)
```

The first call computes every formula; later calls compute what depends on the
cells changed since. The result says what could not be computed, such as a
circular reference. Package `calc` evaluates formulas over data of your own, and
`calc.Registry` adds functions.

## Pivot tables

`Sheet.AddPivotTable` makes one, `PivotTable.SetLayout` changes it and
`Workbook.RefreshPivotTables` rebuilds all of them from their sources. Their
cells are ordinary cells of the sheet.

```go
wb := spreadsheet.New()
data := wb.SheetAt(0)
if err := data.SetName("Data"); err != nil {
	return err
}
for i, row := range []struct {
	region string
	sales  float64
}{{"East", 100}, {"West", 300}, {"East", 200}} {
	data.CellAt(i+2, 1).SetString(row.region)
	data.CellAt(i+2, 2).SetNumber(row.sales)
}
data.Cell("A1").SetString("Region")
data.Cell("B1").SetString("Sales")
summary, err := wb.AddSheet("Summary")
if err != nil {
	return err
}
_, err = summary.AddPivotTable(spreadsheet.Ref{Row: 1, Column: 1}, spreadsheet.PivotOptions{
	Source: spreadsheet.PivotSource{Sheet: "Data", Range: "A1:B4"},
	PivotLayout: spreadsheet.PivotLayout{
		Rows: []spreadsheet.PivotField{{Name: "Region"}},
		Data: []spreadsheet.PivotData{{Field: "Sales"}},
	},
})
if err != nil {
	return err
}
fmt.Println(summary.Cell("A2").DisplayText(), summary.Cell("B2").DisplayText())
```
