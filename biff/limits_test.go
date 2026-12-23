package biff

import (
	"bytes"
	"errors"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func TestRecordLimits(t *testing.T) {
	b := workbook8(t, nil, Record{recNumber, data(0, 0, 0, 1.0)}, Record{recNumber, data(1, 0, 0, 2.0)})
	for name, lim := range map[string]diag.Limits{"MaxRecordCount": {MaxRecordCount: 2}, "MaxRecordSize": {MaxRecordSize: 12}} {
		var le *diag.LimitError
		if _, _, err := ReadBytes(b, WithLimits(lim)); !errors.As(err, &le) || le.Limit != name {
			t.Errorf("Read with %s: %v", name, err)
		}
		r := NewReader(bytes.NewReader(b), WithLimits(lim))
		var err error
		for err == nil {
			_, err = r.Next()
		}
		if !errors.As(err, &le) || le.Limit != name {
			t.Errorf("Reader with %s: %v", name, err)
		}
		if _, err := OpenStreamBytes(b, WithLimits(lim)); !errors.As(err, &le) || le.Limit != name {
			t.Errorf("OpenStream with %s: %v", name, err)
		}
	}
}

// Excel reads no stored form of a function passed as a value in these files,
// so the formula is left out, reported, and the value kept.
func TestFunctionAsValue(t *testing.T) {
	for _, typed := range []string{"BYROW(A1:B2,_xleta.SUM)", "BYROW(A1:B2,SUM)"} {
		wb := spreadsheet.New()
		s, err := wb.AddSheet("S")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Cell("D1").SetFormula(typed); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		loss, err := Write(&out, wb)
		if err != nil || loss.Lossless() {
			t.Fatal(err, loss)
		}
		if f, ok := read(t, out.Bytes()).Sheet("S").Cell("D1").Formula(); ok {
			t.Errorf("%s was written: %q", typed, f.Text)
		}
	}
}
