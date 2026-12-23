package onedocument

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"
)

// A binary document or presentation with macros keeps them in a macro-enabled
// format and loses them, with a loss reported, in any other.
func TestConvertBinaryMacros(t *testing.T) {
	doc, err := os.ReadFile("officecrypt/testdata/plain.doc")
	if err != nil {
		t.Fatal(err)
	}
	file, err := ole.OpenBytes(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/Macros/PROJECT", "/Macros/VBA/dir"} {
		if err := file.SetStream(path, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	var withMacros bytes.Buffer
	if _, err := file.WriteTo(&withMacros); err != nil {
		t.Fatal(err)
	}
	word, err := OpenBytes(withMacros.Bytes())
	if err != nil {
		t.Fatal(err)
	}

	// A presentation given the project that reading a file with one gives it.
	ppt, err := os.ReadFile("officecrypt/testdata/plain.ppt")
	if err != nil {
		t.Fatal(err)
	}
	slides, err := OpenBytes(ppt)
	if err != nil {
		t.Fatal(err)
	}
	deck := slides.model.(*presentation.Presentation)
	pkg := deck.Package()
	part, err := pkg.Add("/ppt/vbaProject.bin", "application/vnd.ms-office.vbaProject", []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	rels, err := pkg.MainPart().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rels.Add("http://schemas.microsoft.com/office/2006/relationships/vbaProject", part)
	if err := deck.SetFormat(format.PPTM); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		file   *File
		to     format.Format
		macros bool
		loss   string
	}{
		{word, format.DOCM, true, ""}, {word, format.DOCX, false, "doc.macros"}, {word, format.ODT, false, "doc.macros"},
		{slides, format.PPTM, true, ""}, {slides, format.PPTX, false, "ppt.macros"}, {slides, format.PPSX, false, "ppt.macros"},
		// The file itself keeps its project.
		{slides, format.PPTM, true, ""},
	} {
		var out bytes.Buffer
		report, err := c.file.Write(&out, c.to)
		if err != nil {
			t.Fatalf("%v: %v", c.to, err)
		}
		lost := false
		if report != nil {
			for _, l := range report.Losses() {
				lost = lost || strings.HasSuffix(l.Code, ".macros") && l.Code == c.loss
			}
		}
		if lost != (c.loss != "") {
			t.Errorf("%v: loss %q reported: %v", c.to, c.loss, lost)
		}
		if c.to == format.ODT {
			continue
		}
		got, err := opc.Open(bytes.NewReader(out.Bytes()), int64(out.Len()))
		if err != nil {
			t.Fatal(err)
		}
		project := false
		for p := range got.Parts() {
			project = project || p.ContentType() == "application/vnd.ms-office.vbaProject"
		}
		main := got.MainPart().ContentType()
		if project != c.macros || strings.Contains(main, "macroEnabled") != c.macros {
			t.Errorf("%v: project %v, main part %s", c.to, project, main)
		}
	}
}
