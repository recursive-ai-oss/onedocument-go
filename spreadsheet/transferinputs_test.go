package spreadsheet_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// whatIf is a sheet with a data table of B1 (ten times H1) at B2:B4, its values
// in A2:A4 and its input cell in H1.
func whatIf(t *testing.T) (*spreadsheet.Workbook, *spreadsheet.Sheet) {
	t.Helper()
	w := spreadsheet.New()
	s := w.SheetAt(0)
	must(t, s.Cell("H1").SetNumber(2))
	must(t, s.Cell("B1").SetFormula("H1*10"))
	for i := range 3 {
		must(t, s.Cell(fmt.Sprintf("A%d", i+2)).SetNumber(float64(i+1)))
	}
	must(t, s.Cell("B2").SetDataTableFormula(rng("B2:B4"), spreadsheet.Ref{}, ref("H1")))
	return w, s
}

// input checks the input cell and the results of the data table at a cell, as
// the model has them after a recalculation and after writing and reading.
func input(t *testing.T, w *spreadsheet.Workbook, at, want string, results ...float64) {
	t.Helper()
	_, err := w.Recalculate()
	must(t, err)
	for _, w := range []*spreadsheet.Workbook{w, reopen(t, w)} {
		s := w.SheetAt(0)
		f, ok := s.Cell(at).Formula()
		got := ""
		if f.ColumnInput != (spreadsheet.Ref{}) {
			got = f.ColumnInput.String()
		}
		if !ok || got != want {
			t.Errorf("%s: input %q, want %q", at, got, want)
		}
		first := ref(at)
		for i, v := range results {
			if got := s.CellAt(first.Row+i, first.Column).Value().Number; got != v {
				t.Errorf("%s: result %d is %v, want %v", at, i, got, v)
			}
		}
	}
}

func TestMoveDataTable(t *testing.T) {
	// The input cell moves: the table follows it.
	w, s := whatIf(t)
	must(t, s.MoveRange(rng("H1"), s.Cell("J5")))
	input(t, w, "B2", "J5", 10, 20, 30)
	// The table moves: it still refers to the same cell.
	must(t, s.MoveRange(rng("A1:B4"), s.Cell("D10")))
	input(t, w, "E11", "J5", 10, 20, 30)
	// Both move together.
	must(t, s.MoveRange(rng("D5:J13"), s.Cell("E6")))
	input(t, w, "F12", "K6", 10, 20, 30)
	// The input cell is written over: it is deleted.
	must(t, s.Cell("A20").SetNumber(7))
	must(t, s.MoveRange(rng("A20"), s.Cell("K6")))
	input(t, w, "F12", "")
}

func TestCopyDataTable(t *testing.T) {
	w, s := whatIf(t)
	must(t, s.CopyRange(rng("A1:H4"), s.Cell("C10")))
	input(t, w, "D11", "J10", 10, 20, 30)
	input(t, w, "B2", "H1", 10, 20, 30)
	// Copying over an input cell leaves the reference as it is.
	must(t, s.CopyRange(rng("A2"), s.Cell("H1")))
	input(t, w, "B2", "H1")
	// An input pushed off the sheet is deleted.
	must(t, s.Cell("C20").SetDataTableFormula(rng("C20:C21"), spreadsheet.Ref{}, ref("A10")))
	must(t, s.CopyRange(rng("C20:C21"), s.Cell("F3")))
	input(t, w, "F3", "")
}

func TestDataTableTransferRefusals(t *testing.T) {
	w, s := whatIf(t)
	other, err := w.AddSheet("Other")
	must(t, err)
	before := saved(t, w)
	for name, err := range map[string]error{
		"the input cell alone": s.MoveRange(rng("H1"), other.Cell("H1")),
		"the table alone":      s.MoveRange(rng("A1:B4"), other.Cell("A1")),
		"to the first column":  s.MoveRange(rng("B2:B4"), s.Cell("A10")),
		"a copy to the top":    s.CopyRange(rng("B2:B4"), s.Cell("D1")),
	} {
		if !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if string(before) != string(saved(t, w)) {
		t.Error("a refused transfer changed the workbook")
	}
	// With its input the table goes to the other sheet.
	must(t, s.MoveRange(rng("A1:H4"), other.Cell("A1")))
	if f, _ := other.Cell("B2").Formula(); f.ColumnInput != ref("H1") {
		t.Errorf("input %v", f.ColumnInput)
	}
}

// TestEditsFollowAlternateAnchors moves the anchors inside mc:AlternateContent
// with their cells, in every branch, and leaves the drawing byte for byte when
// an edit does not concern it.
func TestEditsFollowAlternateAnchors(t *testing.T) {
	anchor := func(row int) string {
		return fmt.Sprintf(`<twoCellAnchor><from><col>0</col><colOff>0</colOff><row>%d</row><rowOff>0</rowOff></from>`+
			`<to><col>1</col><colOff>0</colOff><row>%d</row><rowOff>0</rowOff></to><sp/><clientData/></twoCellAnchor>`, row, row+1)
	}
	alternate := func(row int) string {
		return `<mc:AlternateContent><mc:Choice xmlns:a14="http://schemas.microsoft.com/office/drawing/2010/main" Requires="a14">` +
			anchor(row) + `</mc:Choice><mc:Fallback>` + anchor(row) + `</mc:Fallback></mc:AlternateContent>`
	}
	for name, edit := range map[string]func(s *spreadsheet.Sheet) error{
		"insert": func(s *spreadsheet.Sheet) error { return s.InsertRows(1, 2) },
		"move":   func(s *spreadsheet.Sheet) error { return s.MoveRange(rng("A5:B6"), s.Cell("A7")) },
	} {
		w := spreadsheet.New()
		s := w.SheetAt(0)
		part, err := w.Package().Add("/xl/drawings/drawing1.xml", "application/vnd.openxmlformats-officedocument.drawing+xml",
			[]byte(`<wsDr xmlns="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" `+
				`xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">`+alternate(4)+`</wsDr>`))
		must(t, err)
		rels, err := s.Part().Relationships()
		must(t, err)
		rel := rels.Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing", part)
		_, err = s.Node().AppendXML(`<drawing xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
			`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:id="` + rel.ID + `"/>`)
		must(t, err)
		drawingOf := func() string {
			b, err := reopen(t, w).Package().Part("/xl/drawings/drawing1.xml").Data()
			must(t, err)
			return string(b)
		}
		plain := drawingOf()
		must(t, s.Cell("D1").SetNumber(1))
		if got := drawingOf(); got != plain {
			t.Errorf("a cell edit rewrote the drawing: %s", got)
		}
		must(t, edit(s))
		want := strings.ReplaceAll(strings.ReplaceAll(plain, "<row>5</row>", "<row>7</row>"), "<row>4</row>", "<row>6</row>")
		if got := drawingOf(); got != want {
			t.Errorf("%s: %s", name, got)
		}
		must(t, s.AddPicture(ref("D2"), spreadsheet.Picture{Data: []byte("\x89PNG\r\n\x1a\n"), Width: 9525, Height: 9525,
			ContentType: "image/png", Extension: "png"}))
		kept := strings.TrimSuffix(want[strings.Index(want, "<mc:AlternateContent"):], "</wsDr>")
		if got := drawingOf(); !strings.Contains(got, kept) {
			t.Errorf("an added picture rewrote the alternatives: %s", got)
		}
	}
}
