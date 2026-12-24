package biff

import (
	"bytes"
	"fmt"
	"runtime"
	"testing"

	"recursiveai.org/go/onedocument/ole"
)

// art is an OfficeArt record ([MS-ODRAW] 2.2.1).
func art(version, instance, typ int, body ...[]byte) []byte {
	all := bytes.Join(body, nil)
	return data(instance<<4|version, typ, uint32(len(all)), all)
}

// withObject is a workbook with an embedded object, stored in the storage
// MBD0000002A and shown by an EMF picture.
func withObject(t testing.TB, flags int) []byte {
	return withObjects(t, flags, 1, 0)
}

// withObjects is the same with several objects, stored from MBD0000002A on, and
// with rows of a height of their own.
func withObjects(t testing.TB, flags, objects, rows int) []byte {
	emf := append([]byte{1, 0, 0, 0}, make([]byte, 100)...)
	copy(emf[40:], " EMF")
	// Identifier, metafile header with no compression, the metafile.
	blip := art(0, 0x3D4, 0xF01A, make([]byte, 16), data(uint32(len(emf)), make([]byte, 24), uint32(len(emf)), byte(0xFE), byte(0xFE)), emf)
	group := art(0xF, 0, 0xF000, art(0xF, 1, 0xF001, blip))
	// Columns 1 to 3 and rows 2 to 5, from corner to corner.
	anchor := art(0, 0, 0xF010, data(0, 1, 0, 2, 0, 3, 0, 5, 0))
	var shapes [][]byte
	for i := range objects {
		shapes = append(shapes, art(0xF, 0, 0xF004, art(2, 75, 0xF00A, data(uint32(1025+i), uint32(0xA00))),
			art(3, 1, 0xF00B, data(0x4104, uint32(1))), anchor, art(0, 0, 0xF011)))
	}
	drawing := art(0xF, 0, 0xF002, art(0xF, 0, 0xF003, shapes...))
	sheet := []Record{{recDrawing, drawing}}
	for i := range objects {
		// FtCmo, FtPioGrbit, FtPictFmla with a PtgTbl and the storage number, FtEnd.
		sheet = append(sheet, Record{recObj, data(0x15, 18, 8, 1+i, 0x6011, make([]byte, 12), 0x08, 2, flags,
			0x09, 18, 12, 5, uint32(0), []byte{2, 0, 0, 0, 0, 0}, uint32(42+i), 0, 0)})
	}
	for i := range rows {
		sheet = append(sheet, Record{recRow, data(i, 0, 1, 300, uint32(0), uint32(0x40))})
	}
	book := workbook8(t, []Record{{recDrawingGroup, group}}, sheet...)

	f := ole.New()
	if err := f.SetStream("Workbook", book); err != nil {
		t.Fatal(err)
	}
	for i := range objects {
		if err := f.SetStream(fmt.Sprintf("MBD%08X/CONTENTS", 42+i), []byte("the object")); err != nil {
			t.Fatal(err)
		}
	}
	var w bytes.Buffer
	if _, err := f.WriteTo(&w); err != nil {
		t.Fatal(err)
	}
	return w.Bytes()
}

// The sizes of the rows of a sheet are gathered once, not once for each object.
func TestManyObjectsOnATallSheet(t *testing.T) {
	file := withObjects(t, 1, 64, 30_000)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	w, _, err := ReadBytes(file)
	runtime.ReadMemStats(&after)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ole.Objects(w.Package()); err != nil || len(got) != 64 {
		t.Fatalf("%d objects, %v", len(got), err)
	}
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 60 {
		t.Errorf("%d MB allocated", used)
	}
}

func TestEmbeddedObject(t *testing.T) {
	w, losses, err := ReadBytes(withObject(t, 1))
	if err != nil {
		t.Fatal(err)
	}
	objects, err := ole.Objects(w.Package())
	if err != nil || len(objects) != 1 {
		t.Fatalf("%d objects, %v; losses %v", len(objects), err, losses.Losses())
	}
	b, err := objects[0].Data()
	if err != nil {
		t.Fatal(err)
	}
	inner, err := ole.OpenBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := inner.ReadFile("CONTENTS"); string(got) != "the object" {
		t.Errorf("the object holds %q", got)
	}
	var emf, pictures int
	for part := range w.Package().Parts() {
		if part.ContentType() == "image/x-emf" {
			emf++
		}
		if part.ContentType() == "application/vnd.openxmlformats-officedocument.drawing+xml" {
			pictures++
		}
	}
	if emf != 1 || pictures != 0 {
		t.Errorf("%d previews and %d drawings; the preview is written once, as the object's", emf, pictures)
	}
	if !losses.Lossless() {
		for _, l := range losses.Losses() {
			if l.Code != "xls.properties" {
				t.Errorf("lost: %v", l)
			}
		}
	}
}

// A linked object keeps its picture, and the report says what is gone.
func TestLinkedObjectIsReported(t *testing.T) {
	w, losses, err := ReadBytes(withObject(t, pioDDE))
	if err != nil {
		t.Fatal(err)
	}
	if objects, _ := ole.Objects(w.Package()); len(objects) != 0 {
		t.Fatal("a linked object was embedded")
	}
	for _, l := range losses.Losses() {
		if l.Code == "xls.embedded-object" {
			return
		}
	}
	t.Errorf("not reported: %v", losses.Losses())
}
