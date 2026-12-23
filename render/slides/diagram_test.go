package slides_test

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/slides"
	"recursiveai.org/go/onedocument/smartart"
)

func mathFonts(t testing.TB) *layout.Fonts {
	t.Helper()
	fonts := layout.NewFonts()
	for _, data := range [][]byte{testfont.Build("Calibri"), testfont.BuildMath("Cambria Math")} {
		if err := fonts.Add(data); err != nil {
			t.Fatal(err)
		}
	}
	return fonts
}

// written returns the slides painted as SVG and as an uncompressed tagged PDF.
func written(t testing.TB, p *presentation.Presentation) (svg, pdf string, painted *render.Document) {
	t.Helper()
	painted, err := slides.Paint(p, render.WithFonts(mathFonts(t)))
	if err != nil {
		t.Fatal(err)
	}
	var s, d bytes.Buffer
	if err := painted.WriteSVG(&s, 0, render.SVGOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := painted.WritePDF(&d, render.PDFOptions{Uncompressed: true}); err != nil {
		t.Fatal(err)
	}
	return s.String(), d.String(), painted
}

func blank(t testing.TB) (*presentation.Presentation, *presentation.Slide) {
	t.Helper()
	p, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	return p, s
}

const spaces = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" ` +
	`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" `

// A diagram is painted: its boxes and their text.
func TestDiagram(t *testing.T) {
	p, s := blank(t)
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	const ns = `xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	point := func(id int, kind, text string) string {
		return `<dgm:pt modelId="` + strconv.Itoa(id) + `" type="` + kind + `"><dgm:prSet/><dgm:spPr/><dgm:t><a:bodyPr/><a:p><a:r><a:t>` +
			text + `</a:t></a:r></a:p></dgm:t></dgm:pt>`
	}
	data := `<dgm:dataModel ` + ns + `><dgm:ptLst>` + point(0, "doc", "") + point(1, "node", "Plan") +
		`</dgm:ptLst><dgm:cxnLst><dgm:cxn modelId="9" srcId="0" destId="1" srcOrd="0" destOrd="0"/></dgm:cxnLst></dgm:dataModel>`
	def := `<dgm:layoutDef ` + ns + `><dgm:layoutNode name="diagram"><dgm:alg type="lin"/><dgm:constrLst>` +
		`<dgm:constr type="w" for="ch" ptType="node" refType="w"/>` +
		`<dgm:constr type="h" for="ch" ptType="node" refType="h"/></dgm:constrLst>` +
		`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:alg type="tx"/>` +
		`<dgm:shape type="rect"/><dgm:presOf axis="desOrSelf" ptType="node"/></dgm:layoutNode></dgm:forEach></dgm:layoutNode></dgm:layoutDef>`
	slide := s.Part()
	rels, err := slide.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, part := range []struct{ name, kind, content string }{
		{"/ppt/diagrams/data1.xml", "diagramData", data}, {"/ppt/diagrams/layout1.xml", "diagramLayout", def},
	} {
		added, err := p.Package().Add(part.name, "application/xml", []byte(part.content))
		if err != nil {
			t.Fatal(err)
		}
		r := rels.Add(rel+"/"+part.kind, added)
		ids = append(ids, r.ID)
	}
	tree := s.Node().Child("http://schemas.openxmlformats.org/presentationml/2006/main", "cSld").
		Child("http://schemas.openxmlformats.org/presentationml/2006/main", "spTree")
	if _, err := tree.AppendXML(`<p:graphicFrame ` + spaces + `><p:nvGraphicFramePr><p:cNvPr id="2" name="d" descr="the plan"/>` +
		`<p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="0" y="0"/><a:ext cx="2540000" cy="1270000"/></p:xfrm>` +
		`<a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/diagram"><dgm:relIds ` + ns +
		` xmlns:r="` + rel + `" r:dm="` + ids[0] + `" r:lo="` + ids[1] + `"/></a:graphicData></a:graphic></p:graphicFrame>`); err != nil {
		t.Fatal(err)
	}
	svg, pdf, painted := written(t, p)
	if !strings.Contains(svg, ">Plan</text>") || !strings.Contains(svg, "<path") {
		t.Errorf("the diagram is not painted: %s", svg)
	}
	if !strings.Contains(pdf, "the plan") && !strings.Contains(pdf, "/Figure") {
		t.Error("the diagram has no figure")
	}
	want := []render.DiagramReport{{Name: "d", Source: smartart.LaidOut, Reason: smartart.Missing, Shapes: 1}}
	if !slices.Equal(painted.Diagrams, want) {
		t.Errorf("reports %+v", painted.Diagrams)
	}
	never, err := slides.Paint(p, render.WithFonts(mathFonts(t)), render.WithDiagrams(smartart.Never))
	if err != nil {
		t.Fatal(err)
	}
	want = []render.DiagramReport{{Name: "d", Reason: smartart.NotAllowed}}
	if !slices.Equal(never.Diagrams, want) || !never.Has(render.ContentSkipped) {
		t.Errorf("never laid out: %+v %v", never.Diagrams, never.Conditions)
	}
	for _, c := range painted.Conditions {
		t.Errorf("condition %v", c)
	}
}

// An equation among the runs of a paragraph is set and tagged as a formula,
// and the fallback beside it is left out.
func TestEquation(t *testing.T) {
	p, s := blank(t)
	box, err := s.AddTextBox(presentation.Rect{Width: 2540000, Height: 1270000}, "so")
	if err != nil {
		t.Fatal(err)
	}
	paragraph := box.Node().Child("http://schemas.openxmlformats.org/presentationml/2006/main", "txBody").
		Child("http://schemas.openxmlformats.org/drawingml/2006/main", "p")
	if _, err := paragraph.AppendXML(`<mc:AlternateContent ` + spaces +
		`xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">` +
		`<mc:Choice xmlns:a14="http://schemas.microsoft.com/office/drawing/2010/main" Requires="a14"><a14:m>` +
		`<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><m:borderBox><m:borderBoxPr>` +
		`<m:strikeBLTR m:val="1"/></m:borderBoxPr><m:e><m:r><a:rPr sz="2000"/><m:t>x</m:t></m:r></m:e></m:borderBox></m:oMath>` +
		`</a14:m></mc:Choice><mc:Fallback><a:r><a:t>fallback</a:t></a:r></mc:Fallback></mc:AlternateContent>`); err != nil {
		t.Fatal(err)
	}
	svg, pdf, _ := written(t, p)
	if strings.Contains(svg, "fallback") || !strings.Contains(svg, "\U0001D465") {
		t.Errorf("the equation is not painted: %s", svg)
	}
	if !strings.Contains(pdf, "/Formula") || !strings.Contains(pdf, "/Alt") {
		t.Error("no formula in the structure")
	}
	// The background, the letter and the diagonal that crosses the box.
	if n := strings.Count(svg, "<path"); n != 3 {
		t.Errorf("%d paths", n)
	}
}
