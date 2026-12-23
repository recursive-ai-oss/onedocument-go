package xlsb_test

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xlsb"
)

// Excel does not open a table that has a totals row and says that none was ever
// shown, so a binary table with that flag is read without the claim.
func TestTotalsRowNeverShown(t *testing.T) {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	for cell, text := range map[string]string{"A1": "Item", "A2": "a", "A3": "Total"} {
		if err := s.Cell(cell).SetString(text); err != nil {
			t.Fatal(err)
		}
	}
	top, bottom := spreadsheet.Ref{Row: 1, Col: 1}, spreadsheet.Ref{Row: 3, Col: 1}
	if _, err := s.AddTable("T", spreadsheet.Range{From: top, To: bottom}, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := xlsb.Write(&out, w); err != nil {
		t.Fatal(err)
	}
	pkg, err := opc.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	part := pkg.Part("/xl/tables/table1.bin")
	data, err := part.Data()
	if err != nil {
		t.Fatal(err)
	}
	// BrtBeginList starts with the range, then three numbers before the count of
	// totals rows ([MS-XLSB] 2.4.104).
	area := []byte{0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	at := bytes.Index(data, area)
	if at < 0 {
		t.Fatal("no table range")
	}
	data = bytes.Clone(data)
	binary.LittleEndian.PutUint32(data[at+28:], 1)
	part.SetData(data)
	var patched bytes.Buffer
	if _, err := pkg.WriteTo(&patched); err != nil {
		t.Fatal(err)
	}
	read, _, err := xlsb.ReadBytes(patched.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var saved bytes.Buffer
	if _, err := read.WriteTo(&saved); err != nil {
		t.Fatal(err)
	}
	out2, err := opc.OpenBytes(saved.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	x, err := out2.Part("/xl/tables/table1.xml").Data()
	if err != nil {
		t.Fatal(err)
	}
	if xml := string(x); !strings.Contains(xml, `totalsRowCount="1"`) || strings.Contains(xml, "totalsRowShown") {
		t.Errorf("table: %s", xml)
	}
}

// A structured reference says which sheet its table is on ([MS-XLSB]
// 2.5.98.52, ixti), even where the workbook's formulas name other sheets.
func TestStructuredReferenceNamesTheTableSheet(t *testing.T) {
	w := spreadsheet.New()
	first := w.SheetAt(0)
	tables, err := w.AddSheet("Tables")
	if err != nil {
		t.Fatal(err)
	}
	for cell, text := range map[string]string{"A1": "Qty", "A2": "2"} {
		if err := tables.Cell(cell).SetString(text); err != nil {
			t.Fatal(err)
		}
	}
	top, bottom := spreadsheet.Ref{Row: 1, Col: 1}, spreadsheet.Ref{Row: 2, Col: 1}
	if _, err := tables.AddTable("T", spreadsheet.Range{From: top, To: bottom}, spreadsheet.TableOptions{}); err != nil {
		t.Fatal(err)
	}
	// The reference to the first sheet takes the first extern sheet entry.
	if err := first.Cell("A1").SetFormula("Sheet1!B1+SUM(T[Qty])"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := xlsb.Write(&out, w); err != nil {
		t.Fatal(err)
	}
	pkg, err := opc.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	records := func(part string, low, high int) []byte {
		data, err := pkg.Part(part).Data()
		if err != nil {
			t.Fatal(err)
		}
		for rec, err := range xlsb.Records(data) {
			if err != nil {
				t.Fatal(err)
			}
			if int(rec.Type) >= low && int(rec.Type) <= high {
				return rec.Data
			}
		}
		t.Fatalf("%s: no record %d", part, low)
		return nil
	}
	formula := records("/xl/worksheets/sheet1.bin", 8, 11) // BrtFmla*
	at := bytes.Index(formula, []byte{0x18, 0x19})
	if at < 0 {
		t.Fatal("no structured reference")
	}
	ixti := int(binary.LittleEndian.Uint16(formula[at+2:]))
	// BrtExternSheet: a count, then the workbook, first and last sheet of each.
	sheets := records("/xl/workbook.bin", 362, 362)
	if 4+12*ixti+12 > len(sheets) {
		t.Fatalf("ixti %d of % x", ixti, sheets)
	}
	entry := sheets[4+12*ixti:]
	if first, last := binary.LittleEndian.Uint32(entry[4:]), binary.LittleEndian.Uint32(entry[8:]); first != 1 || last != 1 {
		t.Errorf("the reference names sheets %d to %d, the table is on sheet 1", first, last)
	}
}

// Excel does not open a binary workbook that calls PY without the script the
// call names, so the formula is left out and reported.
func TestPythonFormulaIsNotWritten(t *testing.T) {
	w := spreadsheet.New()
	if err := w.SheetAt(0).Cell("D1").SetFormula("PY(0,0)"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	loss, err := xlsb.Write(&out, w)
	if err != nil {
		t.Fatal(err)
	}
	if l := loss.Losses(); len(l) != 1 || l[0].Code != "xlsb.formula" {
		t.Errorf("losses: %v", l)
	}
	r, _, err := xlsb.ReadBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if f, ok := r.SheetAt(0).Cell("D1").Formula(); ok {
		t.Errorf("D1 has the formula %q", f.Text)
	}
}
