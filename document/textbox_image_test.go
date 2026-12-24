package document_test

import (
	"testing"

	"recursiveai.org/go/onedocument/document"
)

// A picture inside a text box is not the picture of the drawing around it.
func TestPictureInTextBoxIsNotTheShapes(t *testing.T) {
	body := `<w:p><w:r><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><wp:extent cx="1" cy="1"/>` +
		`<a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData><wps:wsp xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"><wps:txbx><w:txbxContent>` +
		`<w:p><w:r><a:blip xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:embed="rId9"/></w:r></w:p>` +
		`</w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`
	d := document.New()
	s, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Node().PrependXML(body); err != nil {
		t.Fatal(err)
	}
	found := false
	for p := range s.Paragraphs() {
		for _, it := range p.Items() {
			if g, ok := it.Drawing(); ok {
				found = true
				if id, _ := g.ImageID(); id != "" {
					t.Errorf("the shape has the picture %q of its text box", id)
				}
			}
		}
	}
	if !found {
		t.Fatal("no drawing")
	}
}
