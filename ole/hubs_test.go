package ole_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func ExampleObjects() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("Attached: ")
	object, err := ole.NewEmbedding("notes.txt", []byte("remember"))
	if err != nil {
		panic(err)
	}
	if _, err := p.AddObject(object, 0, 0); err != nil {
		panic(err)
	}
	var file bytes.Buffer
	if _, err := d.WriteTo(&file); err != nil {
		panic(err)
	}

	pkg, err := opc.OpenBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	objects, err := ole.Objects(pkg)
	if err != nil {
		panic(err)
	}
	for _, o := range objects {
		name, data, err := o.File()
		if err != nil {
			panic(err)
		}
		fmt.Println(o.Source, o.ProgID, name, string(data))
	}
	// Output: /word/document.xml Package notes.txt remember
}

// hosts makes a file of each kind holding the object, and says whether the kind
// of file reads it back.
func hosts(t *testing.T, e ole.Embedding) map[string][]byte {
	t.Helper()
	save := func(w io.WriterTo) []byte {
		var b bytes.Buffer
		if _, err := w.WriteTo(&b); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	out := map[string][]byte{}

	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, _ := body.AddParagraph("x")
	for range 2 {
		if _, err := p.AddObject(e, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	out["/word/document.xml"] = save(d)

	wb := spreadsheet.New()
	for _, at := range []string{"B2", "E9"} {
		ref, _ := spreadsheet.ParseRef(at)
		if err := wb.SheetAt(0).AddObject(ref, e, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	out["/xl/worksheets/sheet1.xml"] = save(wb)

	pres, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	slide, err := pres.AddSlide(pres.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := slide.AddObject(e, presentation.Rect{Width: 914400, Height: 914400}); err != nil {
			t.Fatal(err)
		}
	}
	out["/ppt/slides/slide1.xml"] = save(pres)
	return out
}

// reopen reads the file with the package of its kind.
func reopen(source string, file []byte) (err error) {
	switch {
	case strings.HasPrefix(source, "/word/"):
		_, err = document.OpenBytes(file)
	case strings.HasPrefix(source, "/xl/"):
		var wb *spreadsheet.Workbook
		if wb, err = spreadsheet.OpenBytes(file); err == nil {
			err = wb.SheetAt(0).Load()
		}
	default:
		_, err = presentation.OpenBytes(file)
	}
	return err
}

func TestAddReplaceRemove(t *testing.T) {
	first, err := ole.NewEmbedding(`C:\dir\a.txt`, []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	book, err := ole.NewEmbedding("b.xlsx", []byte("PK\x03\x04not really"))
	if err != nil || !book.Package() || book.ProgID != "Excel.Sheet.12" {
		t.Fatal(book.ProgID, err)
	}
	for source, file := range hosts(t, first) {
		if err := reopen(source, file); err != nil {
			t.Fatal(source, err)
		}
		pkg, err := opc.OpenBytes(file)
		if err != nil {
			t.Fatal(err)
		}
		objects, err := ole.Objects(pkg)
		if err != nil || len(objects) != 2 {
			t.Fatal(source, len(objects), err)
		}
		for _, o := range objects {
			name, data, err := o.File()
			if o.Source != source || o.ProgID != "Package" || o.Preview == "" || name != "a.txt" ||
				string(data) != "first" || err != nil {
				t.Fatal(source, o, name, err)
			}
		}
		if err := objects[0].Replace(book); err != nil {
			t.Fatal(source, err)
		}
		if err := objects[1].Remove(); err != nil {
			t.Fatal(source, err)
		}
		if err := objects[1].Remove(); !errors.Is(err, diag.ErrInvalid) {
			t.Fatal(source, "removed twice:", err)
		}
		var out bytes.Buffer
		if _, err := pkg.WriteTo(&out); err != nil {
			t.Fatal(err)
		}
		if err := reopen(source, out.Bytes()); err != nil {
			t.Fatal(source, err)
		}
		again, _ := opc.OpenBytes(out.Bytes())
		left, err := ole.Objects(again)
		if err != nil || len(left) != 1 {
			t.Fatal(source, len(left), err)
		}
		if o := left[0]; o.ProgID != "Excel.Sheet.12" || !strings.HasSuffix(o.Part, ".xlsx") {
			t.Fatal(source, o)
		}
		for part := range again.Parts() {
			if part.ContentType() == ole.ObjectContentType {
				t.Error(source, "the old object is still there:", part.Name())
			}
		}
		if err := left[0].Remove(); err != nil {
			t.Fatal(err)
		}
		main := again.Part(source)
		data, _ := main.Data()
		if bytes.Contains(data, []byte("oleObj")) || bytes.Contains(data, []byte("OLEObject")) {
			t.Errorf("%s still names an object: %s", source, data)
		}
	}
}

func TestLinkedObject(t *testing.T) {
	pkg := opc.New()
	main, err := pkg.Add("/word/document.xml", "application/xml", []byte(
		`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" `+
			`xmlns:o="urn:schemas-microsoft-com:office:office" `+
			`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`+
			`<w:body><w:p><w:r><w:object><o:OLEObject Type="Link" ProgID="Word.Document.12" r:id="rId1"/></w:object></w:r></w:p></w:body></w:document>`))
	if err != nil {
		t.Fatal(err)
	}
	rels, _ := main.Relationships()
	rels.AddExternal(ole.ObjectRelationship, "file:///C:/a.docx")
	objects, err := ole.Objects(pkg)
	if err != nil || len(objects) != 1 {
		t.Fatal(objects, err)
	}
	o := objects[0]
	if o.Link != "file:///C:/a.docx" || o.Part != "" || o.ProgID != "Word.Document.12" {
		t.Fatal(o)
	}
	if _, err := o.Data(); !errors.Is(err, diag.ErrInvalid) {
		t.Fatal(err)
	}
	book, _ := ole.NewEmbedding("a.txt", nil)
	if err := o.Replace(book); !errors.Is(err, diag.ErrUnsupported) {
		t.Fatal(err)
	}
}

// A progId that tries to break out of its attribute stays in it.
func TestProgIDIsEscaped(t *testing.T) {
	e, _ := ole.NewEmbedding("a.txt", []byte("a"))
	e.ProgID = `x"/><evil a="<&`
	for source, file := range hosts(t, e) {
		if err := reopen(source, file); err != nil {
			t.Fatal(source, err)
		}
		pkg, _ := opc.OpenBytes(file)
		objects, err := ole.Objects(pkg)
		if err != nil || len(objects) != 2 || objects[0].ProgID != e.ProgID {
			t.Fatal(source, objects, err)
		}
	}
}
