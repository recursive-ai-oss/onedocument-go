package spreadsheet_test

import (
	"errors"
	"maps"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// sharedBook has a shared formula over B2:D4, written once in B2, and another
// sheet with one that reads the first sheet.
func sharedBook(t *testing.T) *spreadsheet.Workbook {
	t.Helper()
	follow := func(at string) string { return `<c r="` + at + `"><f t="shared" si="0"/><v>1</v></c>` }
	sheet1 := `<worksheet xmlns="` + mainNS + `"><sheetData>` +
		`<row r="2"><c r="B2"><f t="shared" ref="B2:D4" si="0">A2+$A$1</f><v>1</v></c>` + follow("C2") + follow("D2") + `</row>` +
		`<row r="3">` + follow("B3") + follow("C3") + follow("D3") + `</row>` +
		`<row r="4">` + follow("B4") + follow("C4") + follow("D4") + `</row></sheetData></worksheet>`
	sheet2 := `<worksheet xmlns="` + mainNS + `"><sheetData>` +
		`<row r="1"><c r="A1"><f t="shared" ref="A1:A3" si="0">Sheet1!B2</f></c></row>` +
		`<row r="2"><c r="A2"><f t="shared" si="0"/></c></row>` +
		`<row r="3"><c r="A3"><f t="shared" si="0"/></c></row></sheetData></worksheet>`
	workbook := `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS + `"><sheets>` +
		`<sheet name="Sheet1" sheetId="1" r:id="rId1"/><sheet name="Other" sheetId="2" r:id="rId2"/></sheets></workbook>`
	parts := []testPart{{"/xl/workbook.xml", ct + "sheet.main+xml", workbook},
		{"/xl/worksheets/sheet1.xml", ct + "worksheet+xml", sheet1}, {"/xl/worksheets/sheet2.xml", ct + "worksheet+xml", sheet2}}
	w, err := spreadsheet.OpenBytes(build(t, parts, []testRel{{"", "officeDocument", "/xl/workbook.xml"},
		{"/xl/workbook.xml", "worksheet", "/xl/worksheets/sheet1.xml"},
		{"/xl/workbook.xml", "worksheet", "/xl/worksheets/sheet2.xml"}}))
	must(t, err)
	return w
}

func formulas(s *spreadsheet.Sheet) map[string]string {
	out := map[string]string{}
	for c := range s.Cells() {
		if f, ok := c.Formula(); ok {
			out[c.Address()] = f.Text
		}
	}
	return out
}

// wanted is what the block reads before an edit.
var wanted = map[string]string{
	"B2": "A2+$A$1", "C2": "B2+$A$1", "D2": "C2+$A$1",
	"B3": "A3+$A$1", "C3": "B3+$A$1", "D3": "C3+$A$1",
	"B4": "A4+$A$1", "C4": "B4+$A$1", "D4": "C4+$A$1",
}

var otherWanted = map[string]string{"A1": "Sheet1!B2", "A2": "Sheet1!B3", "A3": "Sheet1!B4"}

func without(at ...string) map[string]string {
	m := maps.Clone(wanted)
	for _, a := range at {
		delete(m, a)
	}
	return m
}

func with(m map[string]string, at, text string) map[string]string {
	m[at] = text
	return m
}

func TestSharedFormulaEdits(t *testing.T) {
	type sheet = *spreadsheet.Sheet
	set := func(at string, f func(spreadsheet.Cell) error) func(sheet) error {
		return func(s sheet) error { return f(s.Cell(at)) }
	}
	values := map[string]func(spreadsheet.Cell) error{
		"number": func(c spreadsheet.Cell) error { return c.SetNumber(1) },
		"string": func(c spreadsheet.Cell) error { return c.SetString("x") },
		"rich":   func(c spreadsheet.Cell) error { return c.SetRichText([]spreadsheet.TextRun{{Text: "x"}}) },
		"bool":   func(c spreadsheet.Cell) error { return c.SetBool(true) },
		"error":  func(c spreadsheet.Cell) error { return c.SetError("#N/A") },
		"date":   func(c spreadsheet.Cell) error { return c.SetDate(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)) },
		"clear":  func(c spreadsheet.Cell) error { return c.Clear() },
	}
	type edit struct {
		name string
		do   func(sheet) error
		want map[string]string
	}
	var edits []edit
	for name, f := range values {
		edits = append(edits, edit{name + " over the master", set("B2", f), without("B2")},
			edit{name + " over a follower", set("C3", f), without("C3")})
	}
	edits = append(edits,
		edit{"a formula over the master", set("B2", func(c spreadsheet.Cell) error { return c.SetFormula("1+1") }),
			with(without(), "B2", "1+1")},
		edit{"an array formula from the master", set("B2", func(c spreadsheet.Cell) error {
			return c.SetArrayFormula(rng("B2:C3"), "E1:F2")
		}), with(without("C2", "B3", "C3"), "B2", "E1:F2")},
		edit{"an array formula over the master", set("A2", func(c spreadsheet.Cell) error {
			return c.SetArrayFormula(rng("A2:B2"), "E1:F1")
		}), with(without("B2"), "A2", "E1:F1")},
		edit{"rows before", func(s sheet) error { return s.InsertRows(1, 1) }, map[string]string{
			"B3": "A3+$A$2", "C3": "B3+$A$2", "D3": "C3+$A$2", "B4": "A4+$A$2", "C4": "B4+$A$2", "D4": "C4+$A$2",
			"B5": "A5+$A$2", "C5": "B5+$A$2", "D5": "C5+$A$2"}},
		edit{"rows inside", func(s sheet) error { return s.InsertRows(3, 2) }, map[string]string{
			"B2": "A2+$A$1", "C2": "B2+$A$1", "D2": "C2+$A$1", "B5": "A5+$A$1", "C5": "B5+$A$1", "D5": "C5+$A$1",
			"B6": "A6+$A$1", "C6": "B6+$A$1", "D6": "C6+$A$1"}},
		edit{"columns before", func(s sheet) error { return s.InsertColumns(1, 1) }, map[string]string{
			"C2": "B2+$B$1", "D2": "C2+$B$1", "E2": "D2+$B$1", "C3": "B3+$B$1", "D3": "C3+$B$1", "E3": "D3+$B$1",
			"C4": "B4+$B$1", "D4": "C4+$B$1", "E4": "D4+$B$1"}},
		edit{"columns inside", func(s sheet) error { return s.InsertColumns(3, 1) }, map[string]string{
			"B2": "A2+$A$1", "D2": "B2+$A$1", "E2": "D2+$A$1", "B3": "A3+$A$1", "D3": "B3+$A$1", "E3": "D3+$A$1",
			"B4": "A4+$A$1", "D4": "B4+$A$1", "E4": "D4+$A$1"}},
		edit{"the master's row deleted", func(s sheet) error { return s.DeleteRows(2, 1) }, map[string]string{
			"B2": "A2+$A$1", "C2": "B2+$A$1", "D2": "C2+$A$1", "B3": "A3+$A$1", "C3": "B3+$A$1", "D3": "C3+$A$1"}},
		edit{"a row inside deleted", func(s sheet) error { return s.DeleteRows(3, 1) }, map[string]string{
			"B2": "A2+$A$1", "C2": "B2+$A$1", "D2": "C2+$A$1", "B3": "A3+$A$1", "C3": "B3+$A$1", "D3": "C3+$A$1"}},
		edit{"the master's column deleted", func(s sheet) error { return s.DeleteColumns(2, 1) }, map[string]string{
			"B2": "#REF!+$A$1", "C2": "B2+$A$1", "B3": "#REF!+$A$1", "C3": "B3+$A$1", "B4": "#REF!+$A$1",
			"C4": "B4+$A$1"}},
		edit{"a row before deleted", func(s sheet) error { return s.DeleteRows(1, 1) }, map[string]string{
			"B1": "A1+#REF!", "C1": "B1+#REF!", "D1": "C1+#REF!", "B2": "A2+#REF!", "C2": "B2+#REF!",
			"D2": "C2+#REF!", "B3": "A3+#REF!", "C3": "B3+#REF!", "D3": "C3+#REF!"}},
	)
	for _, e := range edits {
		t.Run(e.name, func(t *testing.T) {
			w := sharedBook(t)
			s := w.SheetAt(0)
			check(t, "before", formulas(s), wanted)
			must(t, e.do(s))
			check(t, "in memory", formulas(s), e.want)
			r := reopen(t, w)
			check(t, "after saving", formulas(r.SheetAt(0)), e.want)
		})
	}
}

func TestSharedFormulaAcrossSheets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		do    func(w *spreadsheet.Workbook) error
		want  map[string]string
		other map[string]string
	}{
		{"rows inside the source", func(w *spreadsheet.Workbook) error { return w.SheetAt(0).InsertRows(3, 1) }, nil,
			map[string]string{"A1": "Sheet1!B2", "A2": "Sheet1!B4", "A3": "Sheet1!B5"}},
		{"the master overwritten", func(w *spreadsheet.Workbook) error { return w.Sheet("Other").Cell("A1").SetNumber(0) },
			wanted, map[string]string{"A2": "Sheet1!B3", "A3": "Sheet1!B4"}},
		{"the source renamed", func(w *spreadsheet.Workbook) error { return w.SheetAt(0).SetName("New name") }, wanted,
			map[string]string{"A1": "'New name'!B2", "A2": "'New name'!B3", "A3": "'New name'!B4"}},
		{"sheets moved", func(w *spreadsheet.Workbook) error { return w.MoveSheet(w.SheetAt(1), 0) }, wanted, otherWanted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := sharedBook(t)
			must(t, tc.do(w))
			for _, w := range []*spreadsheet.Workbook{w, reopen(t, w)} {
				if tc.want != nil {
					name := w.Sheet("Sheet1")
					if name == nil {
						name = w.Sheet("New name")
					}
					check(t, "source", formulas(name), tc.want)
				}
				check(t, "other", formulas(w.Sheet("Other")), tc.other)
			}
		})
	}
}

func TestCopiedSharedFormula(t *testing.T) {
	w := sharedBook(t)
	c, err := w.CopySheet(w.SheetAt(0), "Copy")
	must(t, err)
	check(t, "copy", formulas(c), wanted)
	must(t, c.Cell("B2").SetNumber(1))
	must(t, c.InsertRows(3, 1))
	r := reopen(t, w)
	check(t, "source after editing the copy", formulas(r.SheetAt(0)), wanted)
	check(t, "copied cell", formula(r.Sheet("Copy"), "D5"), "C5+$A$1")
	check(t, "copy count", len(formulas(r.Sheet("Copy"))), 8)
}

// A group whose text cannot be read is not taken apart: nothing is lost.
func TestUnreadableSharedFormula(t *testing.T) {
	w := sharedBook(t)
	w.SheetAt(0).Touch()
	before := save(t, w)
	damaged := entries(t, before)["xl/worksheets/sheet1.xml"]
	part := w.Package().Part("/xl/worksheets/sheet1.xml")
	part.SetData([]byte(replaced(damaged, "A2+$A$1", "A2+(")))
	w, err := spreadsheet.OpenBytes(save(t, w))
	must(t, err)
	s := w.SheetAt(0)
	f := s.Cell("B2")
	for _, err := range []error{f.SetNumber(1), f.Clear(), s.InsertRows(1, 1), f.SetArrayFormula(rng("B2"), "1")} {
		if !errors.Is(err, diag.ErrUnsupported) {
			t.Errorf("error = %v", err)
		}
	}
	if x, ok := s.Cell("B2").Formula(); !ok || x.Text != "A2+(" {
		t.Errorf("the master reads %+v", x)
	}
	if _, ok := s.Cell("D4").Formula(); !ok {
		t.Error("a follower lost its formula")
	}
}
