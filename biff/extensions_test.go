package biff

import (
	"bytes"
	"io"
	"testing"

	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The colours of an XFExt stand for those of its XF only while the checksum of
// XFCRC matches the XF records ([MS-XLS] 2.4.354, 2.4.355).
func TestExtendedColors(t *testing.T) {
	font := Record{0x31, data(200, 0, 0x7FFF, 400, 0, byte(0), byte(0), byte(0), byte(0), byte(1), byte(0), "A")}
	xf := Record{recXF, data(0, 0, 0, byte(0), byte(0), byte(0), byte(0), uint32(0), uint32(1<<26), 0)}
	header := func(typ int) []byte { return data(typ, make([]byte, 10)) }
	ext := Record{recXFExt, data(header(recXFExt), 0, 0, 0, 2,
		0x0D, 20, 2, 0, byte(0x12), byte(0x34), byte(0x56), byte(0xFF), make([]byte, 8),
		0x04, 20, 3, 0, uint32(4), make([]byte, 8))}
	for _, stale := range []bool{false, true} {
		sum := msoCRC(0, xf.Data)
		if stale {
			sum++
		}
		crc := Record{recXFCRC, data(header(recXFCRC), 0, 1, uint32(sum))}
		w := read(t, workbook8(t, []Record{font, xf, crc, ext}, Record{recNumber, data(0, 0, 0, 1.0)}))
		style := w.SheetAt(0).Cell("A1").Style()
		want, fill := spreadsheet.RGB(0x123456), spreadsheet.ThemeColor
		if stale {
			want, fill = spreadsheet.Color{}, 0
		}
		if got := style.Font.Color; got != want {
			t.Errorf("stale %v: font colour %+v, want %+v", stale, got, want)
		}
		if got := style.Fill.Foreground.Kind; !stale && got != fill {
			t.Errorf("stale %v: fill %v", stale, got)
		}
	}
}

// The VBA project travels with the workbook, which is then a macro-enabled one.
func TestMacroProject(t *testing.T) {
	project := []byte("ID=\"{0}\"\r\n")
	f := ole.New()
	for path, b := range map[string][]byte{"/Workbook": workbook8(t, []Record{{recCodeName, data(12, byte(0), "ThisWorkbook")}}),
		"/_VBA_PROJECT_CUR/PROJECT": project, "/_VBA_PROJECT_CUR/VBA/dir": []byte("d")} {
		if err := f.SetStream(path, b); err != nil {
			t.Fatal(err)
		}
	}
	var in bytes.Buffer
	if _, err := f.WriteTo(&in); err != nil {
		t.Fatal(err)
	}
	w := read(t, in.Bytes())
	if w.Format() != format.XLSM {
		t.Fatalf("format %v", w.Format())
	}
	part := w.Package().Part("/xl/vbaProject.bin")
	if part == nil {
		t.Fatal("no VBA part")
	}
	b, err := part.Data()
	if err != nil {
		t.Fatal(err)
	}
	kept, err := ole.OpenBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := kept.Stream("/PROJECT"); err != nil || !sameBytes(got, project) {
		t.Errorf("PROJECT %q, %v", got, err)
	}
	book, err := w.Package().Part("/xl/workbook.xml").Data()
	if err != nil || !bytes.Contains(book, []byte(`codeName="ThisWorkbook"`)) {
		t.Errorf("workbook part without its code name: %v", err)
	}
}

func sameBytes(r io.Reader, want []byte) bool {
	got, err := io.ReadAll(r)
	return err == nil && bytes.Equal(got, want)
}
