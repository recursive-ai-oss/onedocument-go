package spreadsheet_test

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/csv"
	"recursiveai.org/go/onedocument/html"
	"recursiveai.org/go/onedocument/html/htmlsheet"
	"recursiveai.org/go/onedocument/markdown/mdsheet"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func asCSV(t *testing.T, wb *spreadsheet.Workbook) string {
	t.Helper()
	var b bytes.Buffer
	if _, err := csv.Write(&b, wb, csv.NoByteOrderMark(), csv.WithLineEnding("\n")); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func unstored(t *testing.T) *spreadsheet.Workbook {
	t.Helper()
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetNumber(2)
	// B1 and C1 have no value; C1 reads B1, which reads a later cell.
	for cell, formula := range map[string]string{"C1": "B1*10", "B1": "A1+A2", "A2": "A1*3",
		"D1": `"word "&A1`, "E1": "1/0", "F1": `""`} {
		if err := s.Cell(cell).SetFormula(formula); err != nil {
			t.Fatal(err)
		}
	}
	return wb
}

func TestShownFormulas(t *testing.T) {
	wb := unstored(t)
	const want = "2,8,80,word 2,#DIV/0!,\n6,,,,,\n"
	var before, after bytes.Buffer
	if _, err := wb.WriteTo(&before); err != nil {
		t.Fatal(err)
	}
	// Readers may show one workbook at once.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := asCSV(t, wb); got != want {
				t.Errorf("csv = %q, want %q", got, want)
			}
		}()
	}
	wg.Wait()
	var page, md bytes.Buffer
	if _, err := htmlsheet.Write(&page, wb, html.IncludeHidden()); err != nil {
		t.Fatal(err)
	}
	if _, err := mdsheet.Write(&md, wb); err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]string{"html": page.String(), "markdown": md.String()} {
		if !strings.Contains(got, "80") || !strings.Contains(got, "word 2") {
			t.Errorf("%s lacks the results: %s", name, got)
		}
	}
	if text, err := wb.ExtractText(); err != nil || text != "word 2\n" {
		t.Errorf("text = %q, %v", text, err)
	}
	// The workbook is as it was.
	if v := wb.SheetAt(0).Cell("C1").Value(); v.Type != spreadsheet.Empty {
		t.Errorf("C1 holds %v after showing", v)
	}
	if _, err := wb.WriteTo(&after); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before.Bytes(), after.Bytes()) {
		t.Error("showing changed what is saved")
	}

	wb.SetDisplayCalculation(spreadsheet.StoredValuesOnly())
	if got := asCSV(t, wb); got != "2,,,,,\n,,,,,\n" {
		t.Errorf("stored values only: %q", got)
	}
}

func TestShownKeepsStoredValues(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetNumber(1)
	s.Cell("B1").SetFormula("A1+1")
	if _, err := wb.Recalculate(); err != nil {
		t.Fatal(err)
	}
	s.Cell("A1").SetNumber(100) // B1 is stale from here on.
	s.Cell("C1").SetFormula("B1*10")
	if got := asCSV(t, wb); got != "100,2,20\n" {
		t.Errorf("csv = %q", got)
	}
}

func TestShownSpillsClockAndCircles(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetSpillFormula(spreadsheet.Range{From: spreadsheet.Ref{Row: 1, Column: 1}, To: spreadsheet.Ref{Row: 1, Column: 1}}, "SEQUENCE(3)")
	s.Cell("B1").SetFormula("SUM(A1:A3)")
	s.Cell("C1").SetFormula("YEAR(TODAY())")
	s.Cell("D1").SetFormula("D1+1")
	wb.SetDisplayCalculation(spreadsheet.WithClock(func() time.Time { return time.Date(2001, 2, 3, 0, 0, 0, 0, time.UTC) }))
	const want = "1,6,2001,0\n2,,,\n3,,,\n"
	for range 2 {
		if got := asCSV(t, wb); got != want {
			t.Errorf("csv = %q, want %q", got, want)
		}
	}
	if n := len(wb.Defects()); n != 1 {
		t.Errorf("%d defects after showing twice: %v", n, wb.Defects())
	}
	if v := s.Cell("A2").Value(); v.Type != spreadsheet.Empty {
		t.Errorf("A2 holds %v", v)
	}
}

func ExampleWorkbook_SetDisplayCalculation() {
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	sheet.Cell("A1").SetNumber(1200)
	sheet.Cell("B1").SetFormula("A1*2")

	// A formula without a stored value shows its result.
	text, _ := wb.ExtractText()
	fmt.Printf("%q %v\n", text, sheet.Cell("B1").DisplayText() == "")
	var b strings.Builder
	csv.Write(&b, wb, csv.NoByteOrderMark(), csv.WithLineEnding("\n"))
	fmt.Print(b.String())

	wb.SetDisplayCalculation(spreadsheet.StoredValuesOnly())
	b.Reset()
	csv.Write(&b, wb, csv.NoByteOrderMark(), csv.WithLineEnding("\n"))
	fmt.Print(b.String())
	// Output:
	// "" true
	// 1200,2400
	// 1200,
}

func TestShownDataTable(t *testing.T) {
	wb := spreadsheet.New()
	s := wb.SheetAt(0)
	s.Cell("A1").SetNumber(2)
	s.Cell("B2").SetFormula("A1*10")
	s.Cell("A3").SetNumber(5)
	fill := spreadsheet.Range{From: spreadsheet.Ref{Row: 3, Column: 2}, To: spreadsheet.Ref{Row: 3, Column: 2}}
	if err := s.Cell("B3").SetDataTableFormula(fill, spreadsheet.Ref{}, spreadsheet.Ref{Row: 1, Column: 1}); err != nil {
		t.Fatal(err)
	}
	if got := asCSV(t, wb); got != "2,\n,20\n5,50\n" {
		t.Errorf("csv = %q", got)
	}
}

// A formula that cannot be computed stays blank, and says so.
func TestShownSaysWhatStaysBlank(t *testing.T) {
	wb := spreadsheet.New()
	wb.SheetAt(0).Cell("A1").SetFormula("1+1")
	var flat bytes.Buffer
	if _, err := wb.WriteFlatTo(&flat); err != nil {
		t.Fatal(err)
	}
	broken := bytes.Replace(flat.Bytes(), []byte("<f>1+1</f>"), []byte("<f>SUM(</f>"), 1)
	if bytes.Equal(broken, flat.Bytes()) {
		t.Fatal("the formula was not found")
	}
	back, err := spreadsheet.Open(bytes.NewReader(broken), int64(len(broken)))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	loss, err := csv.Write(&b, back)
	if err != nil {
		t.Fatal(err)
	}
	noted, listed := false, false
	for _, l := range loss.Losses() {
		noted = noted || l.Code == "loss.formulas-not-calculated"
	}
	for _, d := range back.Defects() {
		listed = listed || d.Code == "calc.formula-not-calculated" && d.Location.Cell == "A1"
	}
	if !noted || !listed {
		t.Errorf("noted %v, listed %v: %v %v", noted, listed, loss.Losses(), back.Defects())
	}
}
