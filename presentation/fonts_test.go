package presentation_test

import (
	"fmt"
	"os"
	"testing"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/presentation"
)

// embedding returns a presentation of one text box in a font that only the
// presentation has.
func embedding(t testing.TB) *presentation.Presentation {
	t.Helper()
	font, err := os.ReadFile("../internal/eot/testdata/noto-sans-black.fntdata")
	if err != nil {
		t.Fatal(err)
	}
	p := presentation.New()
	pkg := p.Package()
	part, err := pkg.Add("/ppt/fonts/font1.fntdata", "application/x-fontdata", font)
	if err != nil {
		t.Fatal(err)
	}
	rels, err := pkg.MainPart().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rel := rels.Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/font", part)
	if _, err := p.Node().AppendXML(`<p:embeddedFontLst xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:embeddedFont>` +
		`<p:font typeface="Noto Sans Black"/><p:regular r:id="` + rel.ID + `"/></p:embeddedFont></p:embeddedFontLst>`); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEmbeddedFonts(t *testing.T) {
	p := embedding(t)
	found := p.EmbeddedFonts()
	if len(found) != 1 || found[0].Family != "Noto Sans Black" || found[0].Bold || len(found[0].Data) < 100_000 {
		t.Fatalf("%d fonts, %v", len(found), p.Defects())
	}
	slide, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := slide.AddTextBox(presentation.Rect{Width: 2540000, Height: 508000}, "text"); err != nil {
		t.Fatal(err)
	}
	// An empty set draws the text with the embedded font alone, and nothing
	// without it.
	if _, err := slides.Layout(p, slides.WithFonts(layout.NewFonts())); err != nil {
		t.Errorf("with the embedded font: %v", err)
	}
	if _, err := slides.Layout(p, slides.WithFonts(layout.NewFonts()), slides.WithoutEmbeddedFonts()); err == nil {
		t.Error("laid out without any font")
	}
}

func ExamplePresentation_EmbeddedFonts() {
	for _, f := range presentation.New().EmbeddedFonts() {
		fmt.Println(f.Family)
	}
	// Output:
}
