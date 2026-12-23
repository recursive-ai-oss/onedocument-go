package spreadsheet_test

import (
	"bytes"
	"fmt"
	"time"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func Example() {
	wb := spreadsheet.New()
	sheet := wb.Sheet("Sheet1")
	sheet.Cell("A1").SetString("Sales")
	sheet.Cell("B1").SetNumber(1200)
	sheet.Cell("B2").SetFormula("=B1*2")

	var file bytes.Buffer
	if _, err := wb.WriteTo(&file); err != nil {
		panic(err)
	}
	wb, err := spreadsheet.OpenBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	for c := range wb.SheetAt(0).Cells() {
		f, _ := c.Formula()
		fmt.Printf("%s %v %q %q\n", c.Address(), c.Type(), c.DisplayText(), f.Text)
	}
	// Output:
	// A1 string "Sales" ""
	// B1 number "1200" ""
	// B2 empty "" "B1*2"
}

func ExampleCell_SetStyle() {
	c := spreadsheet.New().SheetAt(0).Cell("A1")
	c.SetNumber(0.25)
	st := c.Style()
	st.NumberFormat = "0%"
	st.Font.Bold = true
	if err := c.SetStyle(st); err != nil {
		panic(err)
	}
	fmt.Println(c.DisplayText(), c.Style().Font.Bold, c.StyleIndex())
	// Output: 25% true 1
}

func ExampleCell_SetDate() {
	c := spreadsheet.New().SheetAt(0).Cell("A1")
	c.SetDate(time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC))
	n, _ := c.Number()
	fmt.Println(n, c.DisplayText(), c.IsDate())
	// Output: 45352 3/1/2024 true
}

func ExampleCell_SetRichText() {
	c := spreadsheet.New().SheetAt(0).Cell("A1")
	c.SetRichText([]spreadsheet.TextRun{{Text: "very "}, {Text: "bold", Font: &spreadsheet.Font{Bold: true}}})
	fmt.Println(c.Text(), len(c.RichText()))
	// Output: very bold 2
}

func ExampleCell_SetSpillFormula() {
	c := spreadsheet.New().SheetAt(0).Cell("A1")
	c.SetSpillFormula(rng("A1:A3"), "SEQUENCE(3)")
	f, _ := c.Formula()
	fmt.Println(f.Text, f.Range, f.Spill)
	// Output: SEQUENCE(3) A1:A3 true
}

func ExampleSheet_InsertRows() {
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	sheet.Cell("A5").SetFormula("SUM(A1:A4)")
	sheet.Merge(rng("C2:D3"))
	if err := sheet.InsertRows(3, 2); err != nil {
		panic(err)
	}
	f, _ := sheet.Cell("A7").Formula()
	fmt.Println(f.Text, sheet.MergedCells())
	if err := sheet.DeleteColumns(1, 1); err != nil {
		panic(err)
	}
	fmt.Println(sheet.MergedCells())
	// Output:
	// SUM(A1:A6) [C2:D5]
	// [B2:C5]
}

func ExampleWorkbook_AddSheet() {
	wb := spreadsheet.New()
	data := wb.SheetAt(0)
	total, err := wb.AddSheet("Total")
	if err != nil {
		panic(err)
	}
	total.Cell("A1").SetFormula("SUM(Sheet1!A:A)")
	data.SetName("My data")
	wb.MoveSheet(total, 0)
	copied, _ := wb.CopySheet(data, "Backup")
	copied.SetVisibility(spreadsheet.Hidden)
	f, _ := total.Cell("A1").Formula()
	fmt.Println(f.Text)
	wb.RemoveSheet(data)
	f, _ = total.Cell("A1").Formula()
	fmt.Println(f.Text, wb.NumSheets())
	// Output:
	// SUM('My data'!A:A)
	// SUM(#REF!A:A) 2
}

func ExampleSheet_AddTable() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.Cell("A1").SetString("Item")
	table, err := sheet.AddTable("Orders", rng("A1:B4"), spreadsheet.TableOptions{})
	if err != nil {
		panic(err)
	}
	fmt.Println(table.Name(), table.Range(), table.Columns()[0].Name, table.Columns()[1].Name)
	// Output: Orders A1:B4 Item Column2
}

func ExampleSheet_AddValidation() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{rng("A1:A9")}, Type: "list",
		Formula1: `"yes,no"`, ShowError: true})
	v := sheet.Validations()[0]
	fmt.Println(v.Type, v.Ranges, v.Formula1)
	// Output: list [A1:A9] "yes,no"
}

func ExampleSheet_AddConditionalFormat() {
	sheet := spreadsheet.New().SheetAt(0)
	red := spreadsheet.Fill{Pattern: "solid", Foreground: spreadsheet.RGB(0xFFC7CE)}
	sheet.AddConditionalFormat([]spreadsheet.Range{rng("B2:B9")}, spreadsheet.ConditionalRule{
		Type: "cellIs", Operator: "lessThan", Formulas: []string{"0"},
		Style: &spreadsheet.DifferentialStyle{Fill: &red}})
	r := sheet.ConditionalFormats()[0].Rules[0]
	fmt.Println(r.Type, r.Operator, r.Priority, r.Style.Fill.Pattern)
	// Output: cellIs lessThan 1 solid
}

func ExampleSheet_SetHyperlink() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.SetHyperlink(spreadsheet.Hyperlink{Range: rng("A1"), URL: "https://example.org/", Tooltip: "Home"})
	h := sheet.Hyperlinks()[0]
	fmt.Println(h.Range, h.URL, h.Tooltip)
	// Output: A1 https://example.org/ Home
}

func ExampleSheet_SetComment() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.SetComment(ref("B2"), "Ann", "Check this.")
	sheet.AddThreadEntry(ref("C3"), spreadsheet.ThreadEntry{Author: "Bo", Text: "Why?"})
	sheet.AddThreadEntry(ref("C3"), spreadsheet.ThreadEntry{Author: "Ann", Text: "Because."})
	c := sheet.Comments()[0]
	fmt.Println(c.Ref, c.Author, c.Text)
	for _, e := range sheet.Threads()[0].Entries {
		fmt.Println(e.Author, e.Text)
	}
	// Output:
	// B2 Ann Check this.
	// Bo Why?
	// Ann Because.
}

func ExampleSheet_SetView() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.SetView(spreadsheet.View{FrozenRows: 1, ZoomPercent: 120})
	fmt.Println(sheet.View().FrozenRows, sheet.View().ZoomPercent)
	// Output: 1 120
}

func ExampleSheet_SetPageSetup() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.SetPageSetup(spreadsheet.PageSetup{Orientation: "landscape", PaperSize: 9})
	sheet.SetPrintArea(rng("A1:F40"))
	sheet.SetPrintTitles(1, 1, 0, 0)
	fmt.Println(sheet.PageSetup().Orientation, sheet.PrintArea())
	// Output: landscape [A1:F40]
}

func ExampleSheet_Protect() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.Protect("secret", spreadsheet.Protection{Sort: true})
	ok := sheet.CheckPassword("secret") == nil
	p, on := sheet.Protection()
	fmt.Println(on, ok, p.Sort, p.FormatCells)
	// Output: true true true false
}

func ExampleSheet_SetAutoFilter() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.SetAutoFilter(rng("A1:C10"))
	g, ok := sheet.AutoFilter()
	fmt.Println(g, ok)
	// Output: A1:C10 true
}

func ExampleSheet_Column() {
	sheet := spreadsheet.New().SheetAt(0)
	sheet.Column(2).SetWidthChars(24)
	sheet.Row(1).SetHeightPoints(30)
	sheet.Row(2).SetHidden(true)
	width, _ := sheet.Column(2).WidthChars()
	height, _ := sheet.Row(1).HeightPoints()
	fmt.Println(width, height, sheet.Row(2).Hidden())
	// Output: 24 30 true
}

func ExampleWorkbook_DefineName() {
	wb := spreadsheet.New()
	wb.DefineName(spreadsheet.DefinedName{Name: "Rate", Formula: "Sheet1!$A$1"})
	d, ok := wb.LookupName("rate", "")
	fmt.Println(d.Name, d.Formula, ok)
	// Output: Rate Sheet1!$A$1 true
}

func ExampleStyles_AddNamedStyle() {
	wb := spreadsheet.New()
	wb.Styles().AddNamedStyle("Heading", spreadsheet.Style{Font: spreadsheet.Font{Name: "Calibri", SizePoints: 16, Bold: true}})
	fmt.Println(wb.Styles().NamedStyles())
	// Output: [Heading]
}

func ExampleWorkbook_ExtractText() {
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	sheet.Cell("A1").SetString("name")
	sheet.Cell("B1").SetString("city")
	sheet.Cell("A2").SetString("Ann")
	text, _ := wb.ExtractText()
	fmt.Printf("%q\n", text)
	// Output: "name\tcity\nAnn\n"
}

func ExampleParseRange() {
	g, _ := spreadsheet.ParseRange("$B:$D")
	fmt.Println(g, g.Contains(spreadsheet.Ref{Row: 7, Column: 3}), spreadsheet.ColumnName(28))
	// Output: B:D true AB
}

func ExampleWorkbook_Properties() {
	p, err := spreadsheet.New().Properties()
	if err != nil {
		panic(err)
	}
	p.Set(docprops.Title, "Figures")
	title, ok := p.Get(docprops.Title)
	fmt.Println(title, ok)
	// Output: Figures true
}
