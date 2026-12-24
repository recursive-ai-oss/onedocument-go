package ods_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func Example() {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetNumber(2)
	s.Cell("A2").SetFormula("A1*21")

	var file bytes.Buffer
	if _, err := ods.Write(&file, wb); err != nil {
		panic(err)
	}
	back, _, err := ods.ReadBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	f, _ := back.SheetAt(0).Cell("A2").Formula()
	fmt.Println(f.Text)
	// Output: A1*21
}

// flat makes a flat spreadsheet of the content of its body.
func flat(tables string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><office:document` + odf.Declarations() +
		` xmlns:of="urn:oasis:names:tc:opendocument:xmlns:of:1.2" office:version="1.3" office:mimetype="` + odf.MediaSpreadsheet +
		`"><office:body><office:spreadsheet>` + tables + `</office:spreadsheet></office:body></office:document>`)
}

func TestRoundTrip(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	if err := s.SetName("My Sheet"); err != nil {
		t.Fatal(err)
	}
	s.Cell("A1").SetString("  two  spaces\tand\nlines ")
	s.Cell("B1").SetBool(true)
	s.Cell("C1").SetDate(time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC))
	s.Cell("D1").SetFormula("SUM('My Sheet'!A2:B2)")
	s.Cell("A2").SetNumber(1.5)
	style := s.Cell("A2").Style()
	style.NumberFormat, style.Font.Bold = "#,##0.00", true
	style.Fill = spreadsheet.Fill{Pattern: "solid", Foreground: spreadsheet.RGB(0xFFCC00)}
	if err := s.Cell("A2").SetStyle(style); err != nil {
		t.Fatal(err)
	}
	g, _ := spreadsheet.ParseRange("B3:C4")
	s.Merge(g)
	s.SetComment(spreadsheet.Ref{Row: 3, Column: 1}, "Ada", "one\ntwo")
	list, _ := spreadsheet.ParseRange("A6:A8")
	if err := s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{list}, Type: "list", Formula1: `"a,b c"`, AllowBlank: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddConditionalFormat([]spreadsheet.Range{list}, spreadsheet.ConditionalRule{Type: "cellIs", Operator: "greaterThan",
		Formulas: []string{"5"}, Style: &spreadsheet.DifferentialStyle{Font: &spreadsheet.Font{Bold: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := wb.DefineName(spreadsheet.DefinedName{Name: "Total", Formula: "'My Sheet'!$A$2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetView(spreadsheet.View{FrozenRows: 1, FrozenColumns: 2}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []format.Format{format.ODS, format.FODS} {
		var file bytes.Buffer
		if _, err := ods.Write(&file, wb, ods.WithFormat(f)); err != nil {
			t.Fatal(err)
		}
		back, loss, err := ods.ReadBytes(file.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if n := len(loss.Losses()); n != 0 || len(back.Defects()) != 0 {
			t.Error(f, loss.Losses(), back.Defects())
		}
		b := back.SheetAt(0)
		for _, ref := range []string{"A1", "B1", "C1", "A2"} {
			if got, want := b.Cell(ref).Value(), s.Cell(ref).Value(); got != want {
				t.Error(f, ref, got, want)
			}
		}
		if got := b.Cell("D1"); true {
			if formula, ok := got.Formula(); !ok || formula.Text != "SUM('My Sheet'!A2:B2)" {
				t.Error(f, "formula", formula.Text)
			}
		}
		if st := b.Cell("A2").Style(); st.NumberFormat != "#,##0.00" || !st.Font.Bold || st.Fill.Pattern != "solid" {
			t.Error(f, "style", st.NumberFormat, st.Font.Bold, st.Fill)
		}
		if m := b.MergedCells(); len(m) != 1 || m[0] != g {
			t.Error(f, "merged", m)
		}
		if c := b.Comments(); len(c) != 1 || c[0].Text != "one\ntwo" || c[0].Author != "Ada" {
			t.Error(f, "comments", c)
		}
		if v := b.Validations(); len(v) != 1 || v[0].Formula1 != `"a,b c"` || v[0].Ranges[0] != list {
			t.Error(f, "validations", v)
		}
		if c := b.ConditionalFormats(); len(c) != 1 || len(c[0].Rules) != 1 || c[0].Rules[0].Formulas[0] != "5" {
			t.Error(f, "conditional", c)
		}
		if n := back.Names(); len(n) != 1 || n[0].Formula != "'My Sheet'!$A$2" {
			t.Error(f, "names", n)
		}
		if v := b.View(); v.FrozenRows != 1 || v.FrozenColumns != 2 {
			t.Error(f, "view", v)
		}
	}
}

// A file that repeats a cell over a whole sheet costs what it holds.
func TestRepeats(t *testing.T) {
	bomb := flat(`<table:table table:name="S"><table:table-column/><table:table-row table:number-rows-repeated="1048576">` +
		`<table:table-cell table:number-columns-repeated="16384" office:value-type="float" office:value="1"/></table:table-row></table:table>`)
	var limit *diag.LimitError
	if _, _, err := ods.ReadBytes(bomb); !errors.As(err, &limit) {
		t.Fatal(err)
	}
	blank := flat(`<table:table table:name="S"><table:table-column table:number-columns-repeated="16384"/>` +
		`<table:table-row><table:table-cell office:value-type="float" office:value="1"/><table:table-cell table:number-columns-repeated="16383"/></table:table-row>` +
		`<table:table-row table:number-rows-repeated="1048575"><table:table-cell table:number-columns-repeated="16384"/></table:table-row></table:table>`)
	wb, _, err := ods.ReadBytes(blank)
	if err != nil {
		t.Fatal(err)
	}
	if n := wb.SheetAt(0).NumCells(); n != 1 {
		t.Error(n)
	}
}

// Copies are bounded on their own, far below what a sheet may hold.
func TestCopiesBound(t *testing.T) {
	file := flat(`<table:table table:name="S"><table:table-row table:number-rows-repeated="1048576">` +
		`<table:table-cell table:number-columns-repeated="3" office:value-type="float" office:value="1"/></table:table-row></table:table>`)
	var limit *diag.LimitError
	if _, _, err := ods.ReadBytes(file); !errors.As(err, &limit) || limit.Limit != "MaxCells" || limit.Max != 1<<21 {
		t.Fatal(err)
	}
}

// A link that would run something is not carried into a file.
func TestScriptLink(t *testing.T) {
	wb := spreadsheet.New()
	wb.SheetAt(0).Cell("A1").SetString("x")
	wb.SheetAt(0).SetHyperlink(spreadsheet.Hyperlink{Range: spreadsheet.Range{From: spreadsheet.Ref{Row: 1, Column: 1}, To: spreadsheet.Ref{Row: 1, Column: 1}},
		URL: "javascript:alert(1)"})
	var file bytes.Buffer
	loss, err := ods.Write(&file, wb, ods.WithFormat(format.FODS))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(file.String(), "javascript") || len(loss.Losses()) == 0 {
		t.Error("the link was written")
	}
}

func FuzzRead(f *testing.F) {
	f.Add(flat(`<table:table table:name="a/b"><table:table-column table:number-columns-repeated="3"/><table:table-row>` +
		`<table:table-cell table:formula="of:=[.A1]" office:value-type="date" office:date-value="2024-01-01" table:number-columns-spanned="2">` +
		`<office:annotation><text:p>n</text:p></office:annotation><text:p><text:a xlink:href="#a.A1">t</text:a></text:p></table:table-cell></table:table-row></table:table>`))
	var file bytes.Buffer
	wb := spreadsheet.New()
	wb.SheetAt(0).Cell("B2").SetNumber(1)
	ods.Write(&file, wb)
	f.Add(file.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := diag.Limits{MaxCells: 10_000, MaxTotalSize: 1 << 22, MaxPartSize: 1 << 20, MaxXMLNodes: 1 << 16}
		ods.ReadBytes(data, ods.WithLimits(lim))
	})
}

// Rows alike share what is written for them; rows that differ in a value, a
// style or a formula do not.
func TestRowsAlikeAndNot(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	for _, c := range []string{"A1", "A2", "A3", "A4", "A5"} {
		s.Cell(c).SetNumber(1)
	}
	s.Cell("A3").SetNumber(2)
	s.Cell("A4").SetFormula("A3")
	style := s.Cell("A5").Style()
	style.NumberFormat = "0.00"
	if err := s.Cell("A5").SetStyle(style); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if _, err := ods.Write(&file, wb, ods.WithFormat(format.FODS)); err != nil {
		t.Fatal(err)
	}
	back, _, err := ods.ReadBytes(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range []string{"A1", "A2", "A3", "A4", "A5"} {
		cell := back.SheetAt(0).Cell(c)
		f, _ := cell.Formula()
		got = append(got, fmt.Sprint(cell.Value().Number, f.Text, cell.Style().NumberFormat == "0.00"))
	}
	if want := "[1false 1false 2false 0A3false 1true]"; fmt.Sprint(got) != want {
		t.Error(got)
	}
}
