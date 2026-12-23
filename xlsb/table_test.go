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
