package spreadsheet_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/numfmt"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const (
	mainNS = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	relNS  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	ct     = "application/vnd.openxmlformats-officedocument.spreadsheetml."
)

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func save(t testing.TB, w *spreadsheet.Workbook) []byte {
	t.Helper()
	var b bytes.Buffer
	_, err := w.WriteTo(&b)
	must(t, err)
	return b.Bytes()
}

func reopen(t testing.TB, w *spreadsheet.Workbook) *spreadsheet.Workbook {
	t.Helper()
	r, err := spreadsheet.OpenBytes(save(t, w))
	must(t, err)
	if d := r.Defects(); len(d) != 0 {
		t.Fatalf("defects after saving: %v", d)
	}
	return r
}

// entries returns the content of the parts of a zip file.
func entries(t testing.TB, data []byte) map[string]string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	must(t, err)
	out := map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		must(t, err)
		b, err := io.ReadAll(rc)
		must(t, err)
		out[f.Name] = string(b)
	}
	return out
}

type testPart struct{ name, contentType, data string }

type testRel struct{ from, typ, to string }

// build makes a package from parts and relationships.
func build(t testing.TB, parts []testPart, rels []testRel) []byte {
	t.Helper()
	p := opc.New()
	added := map[string]*opc.Part{}
	for _, x := range parts {
		part, err := p.Add(x.name, x.contentType, []byte(x.data))
		must(t, err)
		added[x.name] = part
	}
	for _, r := range rels {
		set := p.Relationships()
		if r.from != "" {
			var err error
			set, err = added[r.from].Relationships()
			must(t, err)
		}
		set.Add(relNS+"/"+r.typ, added[r.to])
	}
	var b bytes.Buffer
	_, err := p.WriteTo(&b)
	must(t, err)
	return b.Bytes()
}

// planted is a workbook written the way another producer might: prefixes,
// markup this package does not know, shared and array formulas.
func planted(t testing.TB) []byte {
	t.Helper()
	sheet := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<x:worksheet xmlns:x="` + mainNS + `" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006" ` +
		`xmlns:u="urn:unknown" mc:Ignorable="u" u:sheet="1">` +
		`<!-- kept --><x:dimension ref="A1:C3"/><u:before a="1"/>` +
		`<x:sheetData u:data="2"><x:row r="1" spans="1:3" u:row="r1">` +
		`<x:c r="A1" t="s" u:cell="c1"><x:v>0</x:v><u:child>deep</u:child></x:c>` +
		`<x:c r="B1" t="inlineStr"><x:is><x:t xml:space="preserve"> in line </x:t></x:is></x:c>` +
		`<x:c r="C1"><x:v>1.5</x:v></x:c><u:rowChild/></x:row>` +
		`<x:row r="2"><x:c r="A2"><x:f t="shared" ref="A2:A3" si="0">C1*2</x:f><x:v>3</x:v></x:c>` +
		`<x:c r="B2" t="str"><x:f t="array" ref="B2:B3">UPPER(A1:A2)</x:f><x:v>X</x:v></x:c></x:row>` +
		`<x:row r="3"><x:c r="A3"><x:f t="shared" si="0"/><x:v>0</x:v></x:c><x:c r="B3" t="str"><x:v>Y</x:v></x:c></x:row>` +
		`</x:sheetData><x:extLst><x:ext uri="{1}"><u:thing/></x:ext></x:extLst></x:worksheet>`
	sst := `<sst xmlns="` + mainNS + `" count="1" uniqueCount="1"><si><r><rPr><b/></rPr><t>bo</t></r><r><t>ld</t></r>` +
		`<rPh sb="0" eb="1"><t>no</t></rPh></si></sst>`
	workbook := `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS + `"><sheets>` +
		`<sheet name="Data" sheetId="1" r:id="rId1"/><sheet name="Other" sheetId="2" r:id="rId2"/></sheets></workbook>`
	other := `<worksheet xmlns="` + mainNS + `"><sheetData><row r="1"><c r="A1"><f>SUM(Data!A2:A3)</f><v>3</v></c></row></sheetData></worksheet>`
	return build(t, []testPart{
		{"/xl/workbook.xml", ct + "sheet.main+xml", workbook},
		{"/xl/worksheets/sheet1.xml", ct + "worksheet+xml", sheet},
		{"/xl/worksheets/sheet2.xml", ct + "worksheet+xml", other},
		{"/xl/sharedStrings.xml", ct + "sharedStrings+xml", sst},
		{"/xl/custom.bin", "application/octet-stream", "\x00\x01keep"},
	}, []testRel{
		{"", "officeDocument", "/xl/workbook.xml"},
		{"/xl/workbook.xml", "worksheet", "/xl/worksheets/sheet1.xml"},
		{"/xl/workbook.xml", "worksheet", "/xl/worksheets/sheet2.xml"},
		{"/xl/workbook.xml", "sharedStrings", "/xl/sharedStrings.xml"},
	})
}

func TestValuesRoundTrip(t *testing.T) {
	w := spreadsheet.New()
	s := w.Sheet("sheet1")
	must(t, s.Cell("A1").SetNumber(1200.25))
	must(t, s.Cell("B1").SetString(" two\nlines _x0041_ \x01 "))
	must(t, s.Cell("C1").SetBool(true))
	must(t, s.Cell("D1").SetError("#N/A"))
	must(t, s.Cell("E1").SetFormula("=A1*2"))
	must(t, s.Cell("A2").SetDate(time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC)))
	must(t, s.Cell("B2").SetRichText([]spreadsheet.TextRun{{Text: "plain "}, {Text: "bold", Font: &spreadsheet.Font{Bold: true}}}))
	must(t, s.Cell("A3").SetArrayFormula(spreadsheet.Range{From: spreadsheet.Ref{Row: 3, Column: 1}, To: spreadsheet.Ref{Row: 4, Column: 2}}, "A1:B2"))
	must(t, s.Cell("XFD1048576").SetNumber(1e300))

	if err := s.Cell("B4").SetNumber(1); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("writing into an array formula: %v", err)
	}
	for _, err := range []error{s.Cell("ZZZZ1").SetNumber(1), w.Sheet("none").Cell("A1").SetString("x"),
		s.Cell("A9").SetError("oops")} {
		if !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("error = %v", err)
		}
	}

	r := reopen(t, w)
	s = r.Sheet("Sheet1")
	want := map[string]string{"A1": "1200.25", "B1": " two\nlines _x0041_ \x01 ", "C1": "TRUE", "D1": "#N/A",
		"E1": "", "A2": "3/1/2024", "B2": "plain bold", "XFD1048576": "1E+300"}
	for at, text := range want {
		if got := s.Cell(at).DisplayText(); got != text {
			t.Errorf("%s = %q, want %q", at, got, text)
		}
	}
	if f, ok := s.Cell("E1").Formula(); !ok || f.Text != "A1*2" {
		t.Errorf("E1 formula %+v", f)
	}
	if f, ok := s.Cell("A3").Formula(); !ok || f.Kind != spreadsheet.ArrayFormula || f.Range.String() != "A3:B4" {
		t.Errorf("A3 formula %+v", f)
	}
	if runs := s.Cell("B2").RichText(); len(runs) != 2 || runs[1].Font == nil || !runs[1].Font.Bold {
		t.Errorf("runs %+v", runs)
	}
	if d, ok := s.Cell("A2").Date(); !ok || d.Day() != 1 {
		t.Errorf("date %v %v", d, ok)
	}
	if g, ok := s.Dimension(); !ok || g.String() != "A1:XFD1048576" {
		t.Errorf("dimension %v", g)
	}
	if book := entries(t, save(t, r))["xl/workbook.xml"]; !strings.Contains(book, `fullCalcOnLoad="1"`) {
		t.Errorf("no recalculation asked for: %s", book)
	}
	must(t, s.Cell("A1").Clear())
	if s.Cell("A1").Exists() {
		t.Error("a cleared cell without a style is still used")
	}
}

func TestFormulaForms(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for _, bad := range []string{"SUM(", "1+", "{=A1}", "="} {
		if err := s.Cell("A1").SetFormula(bad); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	must(t, s.Cell("A1").SetFormula("= XLOOKUP(1, B1:B2, C1:C2)"))
	must(t, s.Cell("A2").SetFormula("=SUM( B1 , 2 )"))
	must(t, s.Cell("D1").SetSpillFormula(rng("D1:D3"), "SEQUENCE(3)"))
	r := reopen(t, w)
	s = r.SheetAt(0)
	check(t, "future function", formula(s, "A1"), "XLOOKUP(1,B1:B2,C1:C2)")
	check(t, "as given", formula(s, "A2"), "SUM( B1 , 2 )")
	f, _ := s.Cell("D1").Formula()
	check(t, "spill", fmt.Sprint(f.Spill, f.Range, " ", f.Text), "true D1:D3 SEQUENCE(3)")
	must(t, s.Cell("E1").SetSpillFormula(rng("E1"), "SEQUENCE(1)"))
	out := entries(t, save(t, r))
	check(t, "one metadata record", strings.Count(out["xl/worksheets/sheet1.xml"], `cm="1"`), 2)
	if !strings.Contains(out["xl/metadata.xml"], "xda:dynamicArrayProperties") {
		t.Error("no metadata")
	}
}

func TestSameCallsSameBytes(t *testing.T) {
	make := func() []byte {
		w := spreadsheet.New()
		s := w.SheetAt(0)
		must(t, s.Cell("A1").SetString("x"))
		must(t, s.SetComment(spreadsheet.Ref{Row: 1, Column: 1}, "a", "note"))
		must(t, s.AddThreadEntry(spreadsheet.Ref{Row: 2, Column: 1}, spreadsheet.ThreadEntry{Author: "a", Text: "t"}))
		must(t, s.Protect("secret", spreadsheet.Protection{}))
		return save(t, w)
	}
	if !bytes.Equal(make(), make()) {
		t.Error("the output differs between runs")
	}
}

func TestUntouchedIsKept(t *testing.T) {
	data := planted(t)
	w, err := spreadsheet.OpenBytes(data)
	must(t, err)
	// Reading changes nothing.
	for s := range w.Sheets() {
		for c := range s.Cells() {
			_ = c.DisplayText()
			_, _ = c.Formula()
		}
		s.Tables()
		s.Comments()
	}
	if !bytes.Equal(save(t, w), data) {
		t.Fatal("a workbook that was only read is written differently")
	}

	s := w.Sheet("Data")
	if got := s.Cell("A1").Text(); got != "bold" {
		t.Errorf("shared string %q", got)
	}
	if got := s.Cell("B1").Text(); got != " in line " {
		t.Errorf("inline string %q", got)
	}
	if f, _ := s.Cell("A3").Formula(); f.Text != "C2*2" {
		t.Errorf("shared formula reads %q", f.Text)
	}
	must(t, s.Cell("C1").SetNumber(7))
	must(t, s.Cell("D1").SetString("new"))
	before, after := entries(t, data), entries(t, save(t, w))
	for name, content := range before {
		if name != "xl/worksheets/sheet1.xml" && name != "xl/sharedStrings.xml" && after[name] != content {
			t.Errorf("%s changed:\n%s", name, after[name])
		}
	}
	got := after["xl/worksheets/sheet1.xml"]
	want := before["xl/worksheets/sheet1.xml"]
	want = strings.Replace(want, ` spans="1:3"`, "", 1)
	want = strings.Replace(want, `<x:v>1.5</x:v></x:c>`, `<x:v>7</x:v></x:c><x:c r="D1" t="s"><x:v>1</x:v></x:c>`, 1)
	want = strings.Replace(want, `ref="A1:C3"`, `ref="A1:D3"`, 1)
	if got != want {
		t.Errorf("edited sheet:\n got %s\nwant %s", got, want)
	}
	if sst := after["xl/sharedStrings.xml"]; !strings.Contains(sst, `<rPh sb="0" eb="1"><t>no</t></rPh></si><si><t>new</t></si></sst>`) ||
		!strings.Contains(sst, `uniqueCount="2"`) {
		t.Errorf("shared strings: %s", sst)
	}
	reopen(t, w)
}

func TestStyles(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	st := spreadsheet.Style{NumberFormat: "0.00%", Font: spreadsheet.Font{Name: "Arial", SizePoints: 12, Bold: true,
		Color: spreadsheet.Theme(4, 0.4)}, Fill: spreadsheet.Fill{Pattern: "solid", Foreground: spreadsheet.RGB(0xFF0000)},
		Border:    spreadsheet.Border{Bottom: spreadsheet.BorderLine{Style: "thin"}},
		Alignment: spreadsheet.Alignment{Horizontal: "center", WrapText: true}, Unlocked: true}
	must(t, s.Cell("A1").SetNumber(0.5))
	must(t, s.Cell("A1").SetStyle(st))
	must(t, s.Cell("A2").SetStyle(st))
	if w.Styles().Len() != 2 {
		t.Errorf("%d formats, want the default and one more", w.Styles().Len())
	}
	must(t, w.Styles().AddNamedStyle("Money", spreadsheet.Style{NumberFormat: "#,##0.00 [$€]"}))
	must(t, s.Cell("A3").SetStyle(spreadsheet.Style{Name: "Money", NumberFormat: "#,##0.00 [$€]"}))
	must(t, s.Row(5).SetStyle(spreadsheet.Style{Font: spreadsheet.Font{Italic: true}}))
	must(t, s.Column(3).SetStyle(spreadsheet.Style{NumberFormat: "0.000"}))
	must(t, s.Cell("B5").SetNumber(1))
	must(t, s.Cell("C9").SetNumber(1))

	r := reopen(t, w)
	s = r.SheetAt(0)
	got := s.Cell("A1").Style()
	if got != st {
		t.Errorf("style read back:\n got %+v\nwant %+v", got, st)
	}
	if text := s.Cell("A1").DisplayText(); text != "50.00%" {
		t.Errorf("display %q", text)
	}
	if c, ok := r.Styles().ResolveColor(got.Font.Color); !ok || c != 0xFF8EA9DB {
		t.Errorf("theme colour %08X", c)
	}
	if n := s.Cell("A3").Style().Name; n != "Money" {
		t.Errorf("named style %q", n)
	}
	if !s.Cell("B5").Style().Font.Italic || !s.Cell("Z5").Style().Font.Italic {
		t.Error("row style not applied")
	}
	if text := s.Cell("C9").DisplayText(); text != "1.000" {
		t.Errorf("column style: %q", text)
	}
}

func TestDateSystems(t *testing.T) {
	day := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	for system, serial := range map[numfmt.DateSystem]float64{numfmt.Date1900: 45352.5, numfmt.Date1904: 43890.5} {
		w := spreadsheet.New()
		must(t, w.SetDateSystem(system))
		must(t, w.SheetAt(0).Cell("A1").SetDate(day))
		r := reopen(t, w)
		c := r.SheetAt(0).Cell("A1")
		if n, _ := c.Number(); n != serial || r.DateSystem() != system {
			t.Errorf("serial %v, want %v", n, serial)
		}
		if d, ok := c.Date(); !ok || !d.Equal(day) {
			t.Errorf("date %v", d)
		}
	}
}

// book makes a workbook with everything that refers to cells.
func book(t *testing.T) *spreadsheet.Workbook {
	t.Helper()
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for i, v := range [][2]any{{"Item", "Price"}, {"a", 1.0}, {"b", 2.0}, {"c", 3.0}} {
		must(t, s.CellAt(i+1, 1).SetString(v[0].(string)))
		if n, ok := v[1].(float64); ok {
			must(t, s.CellAt(i+1, 2).SetNumber(n))
		} else {
			must(t, s.CellAt(i+1, 2).SetString(v[1].(string)))
		}
	}
	must(t, s.Cell("B6").SetFormula("SUM(B2:B4)+$B$3"))
	other, err := w.AddSheet("My Sum")
	must(t, err)
	must(t, other.Cell("A1").SetFormula("Sheet1!B6+B1"))
	_, err = s.AddTable("Prices", rng("A1:B4"), spreadsheet.TableOptions{})
	must(t, err)
	must(t, w.DefineName(spreadsheet.DefinedName{Name: "Total", Formula: "Sheet1!$B$6"}))
	must(t, s.Merge(rng("D2:E3")))
	must(t, s.SetHyperlink(spreadsheet.Hyperlink{Range: rng("A3"), URL: "https://example.org/"}))
	must(t, s.SetHyperlink(spreadsheet.Hyperlink{Range: rng("A4"), Location: "Sheet1!B6"}))
	must(t, s.AddValidation(spreadsheet.Validation{Ranges: []spreadsheet.Range{rng("C2:C4")}, Type: "list", Formula1: "$B$2:$B$4"}))
	must(t, s.AddConditionalFormat([]spreadsheet.Range{rng("B2:B4")}, spreadsheet.ConditionalRule{Type: "cellIs",
		Operator: "greaterThan", Formulas: []string{"$B$3"}, Style: &spreadsheet.DifferentialStyle{Font: &spreadsheet.Font{Bold: true}}}))
	must(t, s.SetComment(ref("B3"), "me", "why"))
	must(t, s.SetPrintArea(rng("A1:E6")))
	must(t, s.SetAutoFilter(rng("G1:H4")))
	return w
}

func rng(s string) spreadsheet.Range {
	g, err := spreadsheet.ParseRange(s)
	if err != nil {
		panic(err)
	}
	return g
}

func ref(s string) spreadsheet.Ref {
	r, err := spreadsheet.ParseRef(s)
	if err != nil {
		panic(err)
	}
	return r
}

func formula(s *spreadsheet.Sheet, at string) string {
	f, _ := s.Cell(at).Formula()
	return f.Text
}

func name(w *spreadsheet.Workbook, n, sheet string) string {
	d, _ := w.LookupName(n, sheet)
	return d.Formula
}

func check(t *testing.T, what string, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestInsertRows(t *testing.T) {
	w := book(t)
	must(t, w.SheetAt(0).InsertRows(3, 2))
	r := reopen(t, w)
	s := r.SheetAt(0)
	check(t, "B8", formula(s, "B8"), "SUM(B2:B6)+$B$5")
	check(t, "other sheet", formula(r.SheetAt(1), "A1"), "Sheet1!B8+B1")
	check(t, "moved", s.Cell("A5").Text(), "b")
	check(t, "empty", s.Cell("A3").Exists(), false)
	check(t, "name", name(r, "Total", ""), "Sheet1!$B$8")
	check(t, "merge", s.MergedCells(), "[D2:E5]")
	check(t, "table", s.Tables()[0].Range(), "A1:B6")
	check(t, "links", s.Hyperlinks()[0].Range.String()+" "+s.Hyperlinks()[1].Location, "A5 Sheet1!B8")
	v := s.Validations()[0]
	check(t, "validation", fmt.Sprint(v.Ranges, " ", v.Formula1), "[C2:C6] $B$2:$B$6")
	cf := s.ConditionalFormats()[0]
	check(t, "conditional", fmt.Sprint(cf.Ranges, " ", cf.Rules[0].Formulas), "[B2:B6] [$B$5]")
	check(t, "comment", s.Comments()[0].Ref, "B5")
	check(t, "print area", s.PrintArea(), "[A1:E8]")
	g, _ := s.AutoFilter()
	check(t, "filter", g, "G1:H6")
}

func TestDeleteRows(t *testing.T) {
	w := book(t)
	s := w.SheetAt(0)
	if err := s.DeleteRows(1, 1); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("deleting a table's header: %v", err)
	}
	must(t, s.DeleteRows(3, 1))
	r := reopen(t, w)
	s = r.SheetAt(0)
	check(t, "B5", formula(s, "B5"), "SUM(B2:B3)+#REF!")
	check(t, "other sheet", formula(r.SheetAt(1), "A1"), "Sheet1!B5+B1")
	check(t, "moved", s.Cell("A3").Text(), "c")
	check(t, "merge", s.MergedCells(), "[D2:E2]")
	check(t, "table", s.Tables()[0].Range(), "A1:B3")
	check(t, "links", len(s.Hyperlinks()), 1)
	check(t, "comments", len(s.Comments()), 0)
}

func TestInsertAndDeleteColumns(t *testing.T) {
	w := book(t)
	s := w.SheetAt(0)
	must(t, s.Column(2).SetWidthChars(20))
	must(t, s.InsertColumns(2, 1))
	r := reopen(t, w)
	s = r.SheetAt(0)
	check(t, "C6", formula(s, "C6"), "SUM(C2:C4)+$C$3")
	width, _ := s.Column(3).WidthChars()
	check(t, "width", width, 20)
	table := s.Tables()[0]
	check(t, "table", table.Range(), "A1:C4")
	check(t, "columns", table.Columns(), "[{Item   } {Column1   } {Price   }]")
	check(t, "new header", s.Cell("B1").Text(), "Column1")

	must(t, s.DeleteColumns(1, 2))
	r = reopen(t, r)
	s = r.SheetAt(0)
	check(t, "A6", formula(s, "A6"), "SUM(A2:A4)+$A$3")
	check(t, "table", s.Tables()[0].Columns(), "[{Price   }]")
	check(t, "merge", s.MergedCells(), "[C2:D3]")
}

func TestSharedFormulaAcrossAnInsertion(t *testing.T) {
	w, err := spreadsheet.OpenBytes(planted(t))
	must(t, err)
	s := w.Sheet("Data")
	if err := s.InsertRows(3, 1); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("splitting an array formula: %v", err)
	}
	must(t, s.InsertRows(2, 1))
	r := reopen(t, w)
	s = r.Sheet("Data")
	check(t, "A3", formula(s, "A3"), "C1*2")
	check(t, "A4", formula(s, "A4"), "C3*2")
	check(t, "array", formula(s, "B3"), "UPPER(A1:A3)")
	f, _ := s.Cell("B3").Formula()
	check(t, "array range", f.Range, "B3:B4")
	check(t, "other sheet", formula(r.Sheet("Other"), "A1"), "SUM(Data!A3:A4)")
}

func TestOverwritingASharedFormula(t *testing.T) {
	w, err := spreadsheet.OpenBytes(planted(t))
	must(t, err)
	must(t, w.Sheet("Data").Cell("A2").SetNumber(1))
	check(t, "follower", formula(reopen(t, w).Sheet("Data"), "A3"), "C2*2")
}

func TestSheets(t *testing.T) {
	w := book(t)
	s := w.SheetAt(0)
	for _, bad := range []string{"", "a/b", "my sum", "'x", strings.Repeat("x", 32)} {
		if err := s.SetName(bad); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("name %q: %v", bad, err)
		}
	}
	must(t, s.SetName("The Data"))
	check(t, "reference", formula(w.SheetAt(1), "A1"), "'The Data'!B6+B1")
	check(t, "name", name(w, "Total", ""), "'The Data'!$B$6")
	check(t, "scoped name", name(w, "_xlnm.Print_Area", "The Data"), "'The Data'!$A$1:$E$6")
	check(t, "link", s.Hyperlinks()[1].Location, "'The Data'!B6")

	c, err := w.CopySheet(s, "Copy")
	must(t, err)
	check(t, "copied formula", formula(c, "B6"), "SUM(B2:B4)+$B$3")
	check(t, "copied table", c.Tables()[0].Name(), "Prices_2")
	check(t, "copied comment", len(c.Comments()), 1)
	check(t, "copied link", c.Hyperlinks()[0].URL, "https://example.org/")
	must(t, c.SetComment(ref("A1"), "me", "only in the copy"))
	check(t, "the source", len(s.Comments()), 1)

	must(t, w.MoveSheet(c, 0))
	r := reopen(t, w)
	check(t, "order", names(r), "[Copy The Data My Sum]")
	check(t, "scope after move", name(r, "_xlnm.Print_Area", "The Data"), "'The Data'!$A$1:$E$6")
	check(t, "scope of copy", name(r, "_xlnm.Print_Area", "Copy"), "Copy!$A$1:$E$6")

	must(t, r.RemoveSheet(r.Sheet("The Data")))
	r = reopen(t, r)
	check(t, "order", names(r), "[Copy My Sum]")
	check(t, "removed reference", formula(r.SheetAt(1), "A1"), "#REF!B6+B1")
	check(t, "name", name(r, "Total", ""), "#REF!$B$6")
	for part := range r.Package().Parts() {
		if part.Name() == "/xl/worksheets/sheet1.xml" || part.Name() == "/xl/tables/table1.xml" {
			t.Errorf("%s is still there", part.Name())
		}
	}
	if err := r.RemoveSheet(r.SheetAt(0)); err != nil {
		t.Fatal(err)
	}
	if err := r.RemoveSheet(r.SheetAt(0)); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("removing the last sheet: %v", err)
	}
}

func names(w *spreadsheet.Workbook) []string {
	var out []string
	for s := range w.Sheets() {
		out = append(out, s.Name())
	}
	return out
}

func TestFeaturesRoundTrip(t *testing.T) {
	w := book(t)
	s := w.SheetAt(0)
	table := s.Tables()[0]
	must(t, table.Rename("Goods"))
	must(t, table.SetStyle("TableStyleLight1"))
	must(t, table.Resize(rng("A1:C5")))
	if _, err := s.AddTable("Goods", rng("J1:J3"), spreadsheet.TableOptions{}); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a name used twice: %v", err)
	}
	when := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	must(t, s.AddThreadEntry(ref("A2"), spreadsheet.ThreadEntry{Author: "Ann", Text: "first", Time: when}))
	must(t, s.AddThreadEntry(ref("A2"), spreadsheet.ThreadEntry{Author: "Bo", Text: "reply"}))
	view := spreadsheet.View{FrozenRows: 1, FrozenColumns: 2, HideGridLines: true, ZoomPercent: 150}
	must(t, s.SetView(view))
	setup := spreadsheet.PageSetup{Orientation: "landscape", PaperSize: 9, FitToPage: true, FitToWidth: 1,
		Margins: &spreadsheet.PageMargins{Left: 1, Right: 1, Top: 1, Bottom: 1}, Footer: "&CPage &P", PrintGridLines: true}
	must(t, s.SetPageSetup(setup))
	must(t, s.SetPrintTitles(1, 1, 0, 0))
	protection := spreadsheet.Protection{Sort: true, NoSelectLocked: true}
	must(t, s.Protect("pw", protection))
	must(t, w.Protect("pw", spreadsheet.WorkbookProtection{LockStructure: true}))
	must(t, s.Row(2).SetHidden(true))
	must(t, s.Row(3).SetHeightPoints(30))
	must(t, s.Row(4).SetOutlineLevel(2))
	must(t, s.AddConditionalFormat([]spreadsheet.Range{rng("B2:B4")},
		spreadsheet.ConditionalRule{Type: "colorScale", ColorScale: []spreadsheet.ScaleStop{
			{At: spreadsheet.Threshold{Type: "min"}, Color: spreadsheet.RGB(0)},
			{At: spreadsheet.Threshold{Type: "max"}, Color: spreadsheet.RGB(0xFFFFFF)}}},
		spreadsheet.ConditionalRule{Type: "containsText", Text: "a"}))

	r := reopen(t, w)
	s = r.SheetAt(0)
	table = s.Tables()[0]
	check(t, "table", fmt.Sprintln(table.Name(), table.Range(), table.Style(), len(table.Columns())), "Goods A1:C5 TableStyleLight1 3\n")
	threads := s.Threads()
	check(t, "threads", len(threads), 1)
	check(t, "entries", fmt.Sprintln(threads[0].Entries[0].Author, threads[0].Entries[0].Time.Equal(when), threads[0].Entries[1].Text), "Ann true reply\n")
	check(t, "view", s.View(), view)
	got := s.PageSetup()
	check(t, "margins", *got.Margins, *setup.Margins)
	got.Margins, setup.Margins, setup.FitToHeight = nil, nil, 0
	check(t, "page setup", got, setup)
	p, on := s.Protection()
	check(t, "protection", fmt.Sprint(p == protection, on), "true true")
	for password, want := range map[string]bool{"pw": true, "no": false} {
		for what, err := range map[string]error{"sheet": s.CheckPassword(password), "workbook": r.CheckPassword(password)} {
			if !errors.Is(err, diag.ErrPassword) {
				must(t, err)
			}
			check(t, what+" password "+password, err == nil, want)
		}
	}
	h, _ := s.Row(3).HeightPoints()
	check(t, "row", fmt.Sprint(s.Row(2).Hidden(), h, s.Row(4).OutlineLevel()), "true 30 2")
	cf := s.ConditionalFormats()
	check(t, "groups", len(cf), 2)
	check(t, "scale", len(cf[1].Rules[0].ColorScale), 2)
	check(t, "text rule", cf[1].Rules[1].Formulas, `[NOT(ISERROR(SEARCH("a",B2)))]`)
	check(t, "priorities", fmt.Sprint(cf[0].Rules[0].Priority, cf[1].Rules[0].Priority, cf[1].Rules[1].Priority), "1 2 3")

	must(t, s.RemoveConditionalFormat(0))
	must(t, s.RemoveValidation(0))
	check(t, "unmerged", s.Unmerge(rng("D2")), 1)
	check(t, "links removed", s.RemoveHyperlinks(rng("A1:A9")), 2)
	check(t, "comment removed", s.RemoveComment(ref("A2")), true)
	s.RemoveAutoFilter()
	must(t, s.Unprotect())
	must(t, r.Unprotect())
	must(t, r.CheckPassword("any"))
	must(t, s.CheckPassword("any"))
	must(t, s.Tables()[0].Remove())
	r = reopen(t, r)
	s = r.SheetAt(0)
	check(t, "left", fmt.Sprint(len(s.Tables()), len(s.MergedCells()), len(s.Hyperlinks()), len(s.Validations()),
		len(s.Threads()), len(s.ConditionalFormats())), "0 0 0 0 0 1")
}

func TestFormats(t *testing.T) {
	w := spreadsheet.New()
	dir := t.TempDir()
	path := filepath.Join(dir, "a.xlsm")
	must(t, w.SaveFile(path))
	check(t, "format kept", w.Format(), format.XLSX)
	m, err := spreadsheet.OpenFile(path)
	must(t, err)
	defer m.Close()
	check(t, "format by extension", m.Format(), format.XLSM)
	// Saving over the file that is open.
	must(t, m.SheetAt(0).Cell("A1").SetNumber(1))
	must(t, m.SaveFile(path))
	b, err := os.ReadFile(path)
	must(t, err)
	r, err := spreadsheet.OpenBytes(b)
	must(t, err)
	check(t, "value", r.SheetAt(0).Cell("A1").DisplayText(), "1")

	part, err := r.Package().Add("/xl/vbaProject.bin", "application/vnd.ms-office.vbaProject", []byte("x"))
	must(t, err)
	rels, err := r.Package().MainPart().Relationships()
	must(t, err)
	rels.Add("http://schemas.microsoft.com/office/2006/relationships/vbaProject", part)
	if err := r.SetFormat(format.XLSX); !errors.Is(err, diag.ErrUnsupported) {
		t.Errorf("macros as XLSX: %v", err)
	}
	if _, err := spreadsheet.OpenBytes([]byte("not a workbook")); !errors.Is(err, diag.ErrFormat) {
		t.Errorf("junk: %v", err)
	}
}

func TestStrictAndFlat(t *testing.T) {
	var flat bytes.Buffer
	_, err := spreadsheet.New().Package().WriteFlatTo(&flat)
	must(t, err)
	w, err := spreadsheet.OpenBytes(flat.Bytes())
	must(t, err)
	must(t, w.SheetAt(0).Cell("A1").SetString("flat"))
	check(t, "flat", reopen(t, w).SheetAt(0).Cell("A1").Text(), "flat")

	const strict = "http://purl.oclc.org/ooxml/"
	p := opc.New()
	main, err := p.Add("/xl/workbook.xml", ct+"sheet.main+xml", []byte(`<workbook xmlns="`+strict+`spreadsheetml/main" `+
		`xmlns:r="`+strict+`officeDocument/relationships"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`))
	must(t, err)
	sheet, err := p.Add("/xl/worksheets/sheet1.xml", ct+"worksheet+xml",
		[]byte(`<worksheet xmlns="`+strict+`spreadsheetml/main"/>`))
	must(t, err)
	p.Relationships().Add(strict+"officeDocument/relationships/officeDocument", main)
	rels, err := main.Relationships()
	must(t, err)
	rels.Add(strict+"officeDocument/relationships/worksheet", sheet)
	var b bytes.Buffer
	_, err = p.WriteTo(&b)
	must(t, err)
	w, err = spreadsheet.OpenBytes(b.Bytes())
	must(t, err)
	s := w.SheetAt(0)
	must(t, s.Cell("A1").SetString("strict"))
	must(t, s.SetHyperlink(spreadsheet.Hyperlink{Range: rng("A1"), URL: "https://example.org/"}))
	out := entries(t, save(t, w))
	for _, name := range []string{"xl/worksheets/sheet1.xml", "xl/sharedStrings.xml", "xl/_rels/workbook.xml.rels"} {
		if strings.Contains(out[name], "schemas.openxmlformats.org/spreadsheetml") ||
			strings.Contains(out[name], "schemas.openxmlformats.org/officeDocument") {
			t.Errorf("%s mixes conformance classes: %s", name, out[name])
		}
	}
	check(t, "strict", reopen(t, w).SheetAt(0).Cell("A1").Text(), "strict")
}

func TestText(t *testing.T) {
	w := book(t)
	text, err := w.ExtractText()
	must(t, err)
	check(t, "text", text, "Item\tPrice\na\nb\nc\n")
}

func TestLimits(t *testing.T) {
	data := planted(t)
	open := func(l diag.Limits, b []byte) error {
		w, err := spreadsheet.OpenBytes(b, spreadsheet.WithLimits(l))
		if err != nil {
			return err
		}
		s := w.SheetAt(0)
		if err := s.Err(); err != nil {
			return err
		}
		for c := range s.Cells() {
			_ = c.Text()
		}
		return nil
	}
	if err := open(diag.Limits{MaxFormulaLength: 5}, data); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("MaxFormulaLength: %v", err)
	}
	if err := open(diag.Limits{MaxCells: 3}, data); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("MaxCells: %v", err)
	}
	for name, l := range map[string]diag.Limits{"depth": {MaxXMLDepth: 3}, "part": {MaxPartSize: 600}, "nodes": {MaxXMLNodes: 3}} {
		if err := open(l, data); !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A sheet past a limit is not replaced by an empty one.
	w, err := spreadsheet.OpenBytes(data, spreadsheet.WithLimits(diag.Limits{MaxCells: 3}))
	must(t, err)
	if err := w.SheetAt(0).Cell("A1").SetNumber(1); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("writing to a sheet that cannot be read: %v", err)
	}
	if !bytes.Equal(save(t, w), data) {
		t.Error("the unreadable sheet was not kept")
	}

	// The shared string table has the same bound as a sheet.
	many := build(t, []testPart{
		{"/xl/workbook.xml", ct + "sheet.main+xml", `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS + `"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"/xl/worksheets/sheet1.xml", ct + "worksheet+xml", `<worksheet xmlns="` + mainNS + `"><sheetData><row><c t="s"><v>1</v></c></row></sheetData></worksheet>`},
		{"/xl/sharedStrings.xml", ct + "sharedStrings+xml", `<sst xmlns="` + mainNS + `"><si><t>a</t></si><si><t>b</t></si></sst>`},
	}, []testRel{{"", "officeDocument", "/xl/workbook.xml"}, {"/xl/workbook.xml", "worksheet", "/xl/worksheets/sheet1.xml"},
		{"/xl/workbook.xml", "sharedStrings", "/xl/sharedStrings.xml"}})
	limited, err := spreadsheet.OpenBytes(many, spreadsheet.WithLimits(diag.Limits{MaxCells: 1}))
	must(t, err)
	check(t, "the string past the limit", limited.SheetAt(0).Cell("A1").Text(), "")
	if d := limited.Defects(); len(d) != 2 || d[0].Code != "xlsx.shared-strings-unreadable" {
		t.Errorf("defects %v", d)
	}
	if err := limited.SheetAt(0).Cell("B1").SetString("c"); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("adding to a table that cannot be read: %v", err)
	}

	s := spreadsheet.New().SheetAt(0)
	if err := s.Cell("A1").SetString(strings.Repeat("x", spreadsheet.MaxTextLength+1)); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("text: %v", err)
	}
	if err := s.Cell("A1").SetFormula(strings.Repeat("1+", spreadsheet.MaxFormulaLength) + "1"); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("formula: %v", err)
	}
	must(t, s.Protect("pw", spreadsheet.Protection{}))
	s.Node().FirstElement().NextElement().SetAttr("", "spinCount", "4000000000")
	if err := s.CheckPassword("pw"); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("spin count: %v", err)
	}
}

// large is a sheet of rows by 20 columns: numbers, repeated strings, styles
// and a formula column.
func large(t testing.TB, rows int) []byte {
	t.Helper()
	w := spreadsheet.New()
	s := w.SheetAt(0)
	bold := spreadsheet.Style{Font: spreadsheet.Font{Bold: true}}
	for r := 1; r <= rows; r++ {
		for c := 1; c <= 20; c++ {
			cell := s.CellAt(r, c)
			switch {
			case c == 1:
				must(t, cell.SetString("item "+fmt.Sprint(r%100)))
			case c == 20:
				must(t, cell.SetFormula(fmt.Sprintf("B%d+C%d", r, r)))
			default:
				must(t, cell.SetNumber(float64(r*c)+0.5))
			}
		}
		must(t, s.CellAt(r, 1).SetStyle(bold))
	}
	return save(t, w)
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

func TestBytesPerCell(t *testing.T) {
	rows := 50_000
	if testing.Short() {
		rows = 5_000
	}
	for _, tc := range []struct {
		name  string
		data  []byte
		bound float64
	}{
		{"numbers", numbers(t, rows), 24},
		{"mixed with formulas", large(t, rows), 40},
	} {
		w, err := spreadsheet.OpenBytes(tc.data)
		must(t, err)
		before := heap()
		s := w.SheetAt(0)
		must(t, s.Err())
		per := float64(heap()-before) / float64(s.NumCells())
		t.Logf("%s: %d cells, %.1f bytes per cell", tc.name, s.NumCells(), per)
		if per > tc.bound {
			t.Errorf("%s: %.1f bytes per cell, want at most %v", tc.name, per, tc.bound)
		}
		runtime.KeepAlive(w)
	}
}

func numbers(t testing.TB, rows int) []byte {
	t.Helper()
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for r := 1; r <= rows; r++ {
		for c := 1; c <= 20; c++ {
			must(t, s.CellAt(r, c).SetNumber(float64(r*c)))
		}
	}
	return save(t, w)
}

func TestConcurrentReads(t *testing.T) {
	w, err := spreadsheet.OpenBytes(planted(t))
	must(t, err)
	done := make(chan []string)
	for range 8 {
		go func() {
			var out []string
			for s := range w.Sheets() {
				for c := range s.Cells() {
					out = append(out, c.DisplayText())
				}
			}
			done <- out
		}()
	}
	first := <-done
	for range 7 {
		if got := <-done; !slices.Equal(got, first) {
			t.Errorf("readers disagree: %q %q", got, first)
		}
	}
}

func BenchmarkLoad(b *testing.B) {
	data := large(b, 10_000)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		w, err := spreadsheet.OpenBytes(data)
		must(b, err)
		must(b, w.SheetAt(0).Err())
	}
}

func BenchmarkEdit(b *testing.B) {
	w, err := spreadsheet.OpenBytes(large(b, 10_000))
	must(b, err)
	s := w.SheetAt(0)
	must(b, s.Err())
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		must(b, s.CellAt(i%10_000+1, 2).SetNumber(float64(i)))
	}
}

func BenchmarkSave(b *testing.B) {
	w, err := spreadsheet.OpenBytes(large(b, 10_000))
	must(b, err)
	must(b, w.SheetAt(0).Cell("B1").SetNumber(1))
	b.ReportAllocs()
	for b.Loop() {
		_, err := w.WriteTo(io.Discard)
		must(b, err)
	}
}

func FuzzOpen(f *testing.F) {
	f.Add(planted(f))
	f.Add(save(f, spreadsheet.New()))
	w := spreadsheet.New()
	s := w.SheetAt(0)
	must(f, s.Cell("A1").SetString("x"))
	_, err := s.AddTable("T", rng("A1:B3"), spreadsheet.TableOptions{})
	must(f, err)
	must(f, s.AddThreadEntry(ref("C1"), spreadsheet.ThreadEntry{Author: "a", Text: "t"}))
	f.Add(save(f, w))
	limits := diag.Limits{MaxTotalSize: 1 << 22, MaxPartSize: 1 << 20, MaxParts: 100, MaxCells: 10_000, MaxXMLNodes: 1 << 16}
	f.Fuzz(func(t *testing.T, data []byte) {
		w, err := spreadsheet.OpenBytes(data, spreadsheet.WithLimits(limits))
		if err != nil {
			return
		}
		w.Names()
		for s := range w.Sheets() {
			n := 0
			for c := range s.Cells() {
				if n++; n > 1000 {
					break
				}
				_, _, _, _ = c.DisplayText(), c.Style(), c.RichText(), c.IsDate()
				_, _ = c.Formula()
			}
			s.Tables()
			s.MergedCells()
			s.Hyperlinks()
			s.Comments()
			s.Threads()
			s.Validations()
			s.ConditionalFormats()
			s.View()
			s.PageSetup()
		}
		_, _ = w.ExtractText()
		if s := w.SheetAt(0); s.Err() == nil && s.Kind() == spreadsheet.Worksheet {
			_ = s.Cell("A1").SetString("edited")
			_ = s.InsertRows(2, 1)
			_ = s.DeleteColumns(1, 1)
		}
		_, _ = w.WriteTo(io.Discard)
	})
}

func TestProperties(t *testing.T) {
	w := spreadsheet.New()
	p, err := w.Properties()
	must(t, err)
	must(t, p.Set(docprops.Title, "Figures"))
	p, err = reopen(t, w).Properties()
	must(t, err)
	title, _ := p.Get(docprops.Title)
	check(t, "title", title, "Figures")
}

func replaced(s, old, new string) string { return strings.Replace(s, old, new, 1) }
