package pages_test

import (
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/testdoc"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/pages"
	"recursiveai.org/go/onefont"
)

const nsW = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"

func used(t testing.TB, d *document.Document, options ...pages.Option) (string, []string) {
	t.Helper()
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Calibri")); err != nil {
		t.Fatal(err)
	}
	r, err := pages.Layout(d, append(options, pages.WithFonts(fonts))...)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range r.Pages[0].Body {
		if len(l.Runs) > 0 {
			return l.Runs[0].Face.Name(onefont.NameFamily), r.Notes
		}
	}
	t.Fatal("no text")
	return "", nil
}

func TestEmbeddedFonts(t *testing.T) {
	for _, c := range []struct {
		name    string
		rights  uint16
		without bool
		want    string
		refused bool
	}{
		{name: "installable", want: "Inner"},
		{name: "preview and print", rights: 4, want: "Inner"},
		{name: "left unused", without: true, want: "Calibri"},
		{name: "restricted", rights: 2, want: "Calibri", refused: true},
		{name: "no subsetting", rights: 0x100, want: "Calibri", refused: true},
		{name: "bitmaps only", rights: 0x200, want: "Calibri", refused: true},
	} {
		var options []pages.Option
		if c.without {
			options = append(options, pages.WithoutEmbeddedFonts())
		}
		family, notes := used(t, testdoc.Embedding(t, testfont.BuildRights("Inner", c.rights)), options...)
		if family != c.want || slices.Contains(notes, "layout.embedded-font-restricted") != c.refused {
			t.Errorf("%s: set in %q with notes %v", c.name, family, notes)
		}
	}
}

// The bytes of an embedded font come from the file.
func FuzzEmbeddedFont(f *testing.F) {
	f.Add(testfont.BuildRights("Inner", 0))
	f.Add(testfont.Build("Inner"))
	f.Add([]byte("OTTO"))
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Calibri")); err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := pages.Layout(testdoc.Embedding(t, data), pages.WithFonts(fonts)); err != nil {
			t.Log(err)
		}
	})
}

// A floating box sized from the page takes that share of it, and its text is
// set in that width.
func TestRelativeSize(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, err := body.AddParagraph("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Node().AppendXML(`<r xmlns="` + nsW + `"><drawing>` +
		`<wp:anchor xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` +
		`xmlns:wp14="http://schemas.microsoft.com/office/word/2010/wordprocessingDrawing" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" ` +
		`xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape">` +
		`<wp:positionH relativeFrom="page"><wp:posOffset>0</wp:posOffset></wp:positionH>` +
		`<wp:positionV relativeFrom="page"><wp:posOffset>0</wp:posOffset></wp:positionV>` +
		`<wp:extent cx="127000" cy="127000"/><wp:wrapNone/><wp:docPr id="1" name="box"/>` +
		`<a:graphic><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:wsp>` +
		`<wps:txbx><txbxContent><p><r><t>one two three four five six</t></r></p></txbxContent></wps:txbx><wps:bodyPr/>` +
		`</wps:wsp></a:graphicData></a:graphic>` +
		`<wp14:sizeRelH relativeFrom="page"><wp14:pctWidth>50000</wp14:pctWidth></wp14:sizeRelH>` +
		`<wp14:sizeRelV relativeFrom="margin"><wp14:pctHeight>25000</wp14:pctHeight></wp14:sizeRelV>` +
		`</wp:anchor></drawing></r>`); err != nil {
		t.Fatal(err)
	}
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Calibri")); err != nil {
		t.Fatal(err)
	}
	r, err := pages.Layout(d, pages.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	page := r.Pages[0]
	if len(page.Floats) != 1 {
		t.Fatalf("%d floats", len(page.Floats))
	}
	box := page.Floats[0]
	// A Letter page with margins of an inch: half of 612 pt, a quarter of 648.
	if box.Rect.Width != layout.Pt(306) || box.Rect.Height != layout.Pt(162) || len(box.Lines) != 1 {
		t.Errorf("box of %v by %v pt with %d lines", box.Rect.Width.Points(), box.Rect.Height.Points(), len(box.Lines))
	}
}
