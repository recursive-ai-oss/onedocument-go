package xlsb

import (
	"bytes"
	"context"
	"math"
	"os"
	"reflect"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// bothWays writes a workbook with the cells taken from memory and taken from
// the XML of the sheets, which give the same bytes, losses and error. direct
// says whether the last sheet can be taken from memory.
func bothWays(t *testing.T, wb *spreadsheet.Workbook, direct bool, opts ...Option) {
	t.Helper()
	c := newConfig(opts)
	c.stop = stop.New(context.Background())
	write := func(through bool) ([]byte, *diag.LossReport, string) {
		c := c
		c.throughXML = through
		pkg, loss, err := build(wb, c)
		if err != nil {
			return nil, nil, err.Error()
		}
		var b bytes.Buffer
		if _, err := pkg.WriteTo(&b); err != nil {
			return nil, nil, err.Error()
		}
		return b.Bytes(), loss, ""
	}
	want, wantLoss, wantErr := write(true)
	got, loss, err := write(false)
	if err != wantErr {
		t.Fatalf("error %q from memory, %q through XML", err, wantErr)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%d bytes from memory differ from the %d through XML", len(got), len(want))
	}
	if !reflect.DeepEqual(loss, wantLoss) {
		t.Errorf("losses from memory %+v, through XML %+v", loss, wantLoss)
	}
	s := wb.SheetAt(wb.NumSheets() - 1)
	if _, ok := bridge.Rows(wb, s.Part(), c.lim); ok != direct {
		t.Errorf("taken from memory: %v, want %v", ok, direct)
	}
}

func newSheet(t *testing.T) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	t.Helper()
	wb := spreadsheet.New()
	s, err := wb.AddSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	return wb, s
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// filledSheet holds a cell of each kind that can be set.
func filledSheet(t *testing.T) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	t.Helper()
	wb, s := newSheet(t)
	for i, v := range []float64{0, 1, -1.25, 0.1, 1e300, 1e-9, 123456789012, math.Copysign(0, -1)} {
		must(t, s.CellAt(1, i+1).SetNumber(v))
	}
	for i, v := range []string{"", "plain", " spaced ", "_x0041_", "a\r\nb\tc", "bell\x07", "<&>\"'", "bad\xffbytes", "\U0001F600"} {
		must(t, s.CellAt(2, i+1).SetString(v))
	}
	must(t, s.CellAt(3, 1).SetBool(true), s.CellAt(3, 2).SetBool(false), s.CellAt(3, 3).SetError("#DIV/0!"),
		s.CellAt(3, 4).SetDate(time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)),
		s.CellAt(4, 1).SetFormula("SUM(A1:H1)"), s.CellAt(4, 2).SetFormula(`"x"&B2`), s.CellAt(4, 3).SetFormula("1/0"),
		s.CellAt(4, 4).SetFormula("A1>0"), s.CellAt(4, 5).SetFormula("NOSHEET!A1"), s.CellAt(4, 6).SetFormula("RAND()"),
		s.CellAt(2000, 3).SetNumber(7), s.CellAt(2000, 1500).SetNumber(8),
		s.CellAt(5, 1).SetStyle(spreadsheet.Style{NumberFormat: "0.000"}),
		s.Row(1).SetHeightPoints(31.5), s.Row(2).SetHidden(true), s.Row(3).SetOutlineLevel(3),
		s.Row(6).SetStyle(spreadsheet.Style{NumberFormat: "0%"}))
	return wb, s
}

func TestWriteFromMemory(t *testing.T) {
	wb, _ := filledSheet(t)
	bothWays(t, wb, true)
	// Before and after the formulas have values.
	if _, err := wb.Recalculate(); err != nil {
		t.Fatal(err)
	}
	bothWays(t, wb, true)
	// Limits that the XML of the sheet passes or fails alike.
	for _, lim := range []diag.Limits{{MaxFormulaLength: 1}, {MaxXMLNodes: 1 << 20}} {
		bothWays(t, wb, true, WithLimits(lim))
	}
	for _, lim := range []diag.Limits{{MaxXMLNodes: 40}, {MaxXMLDepth: 3}, {MaxXMLAttributes: 2}, {MaxPartSize: 600}} {
		bothWays(t, wb, false, WithLimits(lim))
	}

	// The same workbook read from the binary format and edited.
	var b bytes.Buffer
	if _, err := Write(&b, wb); err != nil {
		t.Fatal(err)
	}
	read, _, err := ReadBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	must(t, read.Sheet("S").CellAt(1, 2).SetNumber(42))
	bothWays(t, read, true)
}

// An array formula covers cells that need records of their own, which only the
// way through XML writes.
func TestWriteFromMemoryLeavesArraysToXML(t *testing.T) {
	wb, s := filledSheet(t)
	must(t, s.CellAt(9, 1).SetArrayFormula(spreadsheet.Range{From: spreadsheet.Ref{Row: 9, Column: 1}, To: spreadsheet.Ref{Row: 10, Column: 2}}, "A1:B2"),
		s.CellAt(11, 1).SetRichText([]spreadsheet.TextRun{{Text: "a"}, {Text: "b", Font: &spreadsheet.Font{Bold: true}}}))
	bothWays(t, wb, false)
}

// Sheets as other programs write them.
func TestWriteFromMemoryOfSheetXML(t *testing.T) {
	const head = `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:a="urn:a"><sheetData>`
	for name, c := range map[string]struct {
		rows   string
		direct bool
	}{
		"shared formulas": {`<row r="1"><c r="A1"><f t="shared" ref="A1:A3" si="0">B1+1</f><v>1</v></c></row>` +
			`<row r="2"><c r="A2"><f t="shared" si="0"/><v>1</v></c></row>` +
			`<row r="3"><c r="A3"><f t="shared" si="0" ca="1"/></c><c r="B3"><f t="shared" si="5"/></c></row>`, true},
		"kinds": {`<row r="1"><c r="A1" t="inlineStr"><is><t>in_x0041_</t></is></c><c r="B1" t="d"><v>2024-03-01</v></c>` +
			`<c r="C1" t="d"><v>soon</v></c><c r="D1" t="e"><v>#ODD!</v></c><c r="E1" t="s"><v>99</v></c><c r="F1" s="4294967295"/></row>`, true},
		"cell attribute":   {`<row r="1"><c r="A1" cm="1"><v>1</v></c></row>`, false},
		"row attribute":    {`<row r="1" a:b="c"><c r="A1"><v>1</v></c></row>`, false},
		"cell extensions":  {`<row r="1"><c r="A1"><v>1</v><extLst/></c></row>`, false},
		"inline rich text": {`<row r="1"><c r="A1" t="inlineStr"><is><r><t>a</t></r></is></c></row>`, false},
		"data table":       {`<row r="1"><c r="A1"><f t="dataTable" ref="A1" r1="B1"/><v>1</v></c></row>`, false},
	} {
		t.Run(name, func(t *testing.T) {
			first, _ := newSheet(t)
			var b bytes.Buffer
			if _, err := first.WriteTo(&b); err != nil {
				t.Fatal(err)
			}
			wb, err := spreadsheet.OpenBytes(b.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			defer wb.Close()
			wb.Sheet("S").Part().SetData([]byte(head + c.rows + `</sheetData></worksheet>`))
			must(t, wb.Sheet("S").CellAt(20, 1).SetNumber(1))
			bothWays(t, wb, c.direct)
		})
	}
}

func TestWriteFromMemoryOfExample(t *testing.T) {
	data, err := os.ReadFile("../examples/report/order.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	wb, err := spreadsheet.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	defer wb.Close()
	c := newConfig(nil)
	c.stop = stop.New(context.Background())
	for s := range wb.Sheets() {
		must(t, s.CellAt(100, 1).SetNumber(1))
	}
	for _, through := range []bool{false, true} {
		c.throughXML = through
		if _, _, err := build(wb, c); err != nil {
			t.Fatal(err)
		}
	}
	last := wb.SheetAt(wb.NumSheets() - 1)
	_, direct := bridge.Rows(wb, last.Part(), c.lim)
	t.Logf("sheet %q taken from memory: %v", last.Name(), direct)
	bothWays(t, wb, direct)
}
