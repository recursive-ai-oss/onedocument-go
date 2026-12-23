package onedocument_test

import (
	"bytes"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/spreadsheet"
)

type fortyService struct{}

func (fortyService) Service(calc.Cell, string, []calc.Value) (calc.Value, bool) {
	return calc.NumberValue(40), true
}

// Opening, recalculating without services and saving keeps the stored results
// in every workbook format that is written.
func TestStoredServiceResultsSurviveEveryFormat(t *testing.T) {
	formulas := []string{`WEBSERVICE("http://x")`, `RTD("p","","t")`, `CUBEVALUE("c","m")`, `_xlfn.STOCKHISTORY("a",1)`, `_xlfn.TRANSLATE("a")`, `_xlfn.IMAGE("http://x")`}
	w := spreadsheet.New()
	s, err := w.AddSheet("S")
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range formulas {
		if err := s.CellAt(i+1, 1).SetFormula(f); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Recalculate(spreadsheet.WithServices(fortyService{})); err != nil {
		t.Fatal(err)
	}
	var first bytes.Buffer
	if _, err := w.WriteTo(&first); err != nil {
		t.Fatal(err)
	}
	for _, to := range []format.Format{format.XLSX, format.XLSM, format.XLSB, format.XLS, format.ODS, format.FODS} {
		data := first.Bytes()
		// Converted before and after recalculating, so that a workbook read
		// from each format is recalculated too.
		for pass := range 2 {
			f, err := onedocument.OpenBytes(data)
			if err != nil {
				t.Fatal(to, err)
			}
			got, err := f.Workbook().Recalculate(spreadsheet.Full())
			if err != nil {
				t.Fatal(to, err)
			}
			if len(got.Kept) != len(formulas) {
				t.Errorf("%v pass %d: kept %v", to, pass, got.Kept)
			}
			var out bytes.Buffer
			if _, err := f.Write(&out, to); err != nil {
				t.Fatal(to, err)
			}
			f.Close()
			data = out.Bytes()
		}
		f, err := onedocument.OpenBytes(data)
		if err != nil {
			t.Fatal(to, err)
		}
		for i := range formulas {
			c := f.Workbook().Sheet("S").CellAt(i+1, 1)
			if v, _ := c.Number(); v != 40 {
				formula, _ := c.Formula()
				t.Errorf("%v: %s holds %+v, formula %v", to, formulas[i], c.Value(), formula)
			}
		}
		f.Close()
	}
}
