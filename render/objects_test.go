package render_test

import (
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/render"
)

// paintObject paints what paint does on one page and returns it as SVG.
func paintObject(t *testing.T, paint func(p *paint.Painter)) (string, []render.Condition) {
	t.Helper()
	fonts := layout.NewFonts()
	for _, data := range [][]byte{testFont("Calibri"), testfont.BuildMath("Cambria Math")} {
		if err := fonts.Add(data); err != nil {
			t.Fatal(err)
		}
	}
	p := newPainter(t, render.WithFonts(fonts))
	p.AddPage(layout.Pt(400), layout.Pt(300))
	paint(p)
	d, err := finish(p)
	if err != nil {
		t.Fatal(err)
	}
	var svg strings.Builder
	if err := d.WriteSVG(&svg, 0, render.SVGOptions{}); err != nil {
		t.Fatal(err)
	}
	return svg.String(), d.Conditions
}

func parse(t *testing.T, xml string) markup.Node {
	t.Helper()
	doc, err := markup.Parse([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Root()
}

// The text of a sheet's shape holds equations that only newer programs read:
// they are set in place of what stands in for them.
func TestShapeTextEquation(t *testing.T) {
	shape := parse(t, `<xdr:sp xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" `+
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">`+
		`<xdr:spPr/><xdr:txBody><a:bodyPr/><a:p><a:r><a:t>so</a:t></a:r><mc:AlternateContent>`+
		`<mc:Choice xmlns:a14="http://schemas.microsoft.com/office/drawing/2010/main" Requires="a14"><a14:m>`+
		`<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"><m:r><m:t>x</m:t></m:r></m:oMath>`+
		`</a14:m></mc:Choice><mc:Fallback><a:r><a:t>fallback</a:t></a:r></mc:Fallback></mc:AlternateContent></a:p></xdr:txBody></xdr:sp>`)
	svg, _ := paintObject(t, func(p *paint.Painter) {
		p.SheetObject(&paint.Objects{}, shape, layout.Rect{Width: layout.Pt(200), Height: layout.Pt(100)})
	})
	if strings.Contains(svg, "fallback") || !strings.Contains(svg, "\U0001D465") || !strings.Contains(svg, ">so</text>") {
		t.Errorf("the text is not painted: %s", svg)
	}
}

// A diagram in a drawing of a document or sheet is laid out in the box of its
// frame.
func TestDiagramFrame(t *testing.T) {
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	const ns = `xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	point := func(id int, kind, text string) string {
		return `<dgm:pt modelId="` + strconv.Itoa(id) + `" type="` + kind + `"><dgm:prSet/><dgm:spPr/><dgm:t><a:bodyPr/><a:p><a:r><a:t>` +
			text + `</a:t></a:r></a:p></dgm:t></dgm:pt>`
	}
	pkg := opc.New()
	add := func(name, content string) *opc.Part {
		part, err := pkg.Add(name, "application/xml", []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		return part
	}
	host := add("/word/document.xml", "<x/>")
	rels, err := host.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	data := rels.Add(rel+"/diagramData", add("/word/diagrams/data1.xml", `<dgm:dataModel `+ns+`><dgm:ptLst>`+point(0, "doc", "")+
		point(1, "node", "Plan")+`</dgm:ptLst><dgm:cxnLst><dgm:cxn modelId="9" srcId="0" destId="1" srcOrd="0" destOrd="0"/></dgm:cxnLst></dgm:dataModel>`))
	def := rels.Add(rel+"/diagramLayout", add("/word/diagrams/layout1.xml", `<dgm:layoutDef `+ns+`><dgm:layoutNode name="diagram">`+
		`<dgm:alg type="lin"/><dgm:constrLst><dgm:constr type="w" for="ch" ptType="node" refType="w"/>`+
		`<dgm:constr type="h" for="ch" ptType="node" refType="h"/></dgm:constrLst><dgm:forEach axis="ch" ptType="node">`+
		`<dgm:layoutNode name="node"><dgm:alg type="tx"/><dgm:shape type="rect"/><dgm:presOf axis="desOrSelf" ptType="node"/>`+
		`</dgm:layoutNode></dgm:forEach></dgm:layoutNode></dgm:layoutDef>`))
	frame := parse(t, `<wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" `+ns+` xmlns:r="`+rel+`">`+
		`<wp:docPr id="1" name="d"/><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/diagram">`+
		`<dgm:relIds r:dm="`+data.ID+`" r:lo="`+def.ID+`"/></a:graphicData></a:graphic></wp:inline>`)
	svg, conditions := paintObject(t, func(p *paint.Painter) {
		p.Graphic(&paint.Objects{Part: host, Package: pkg}, frame, layout.Rect{Width: layout.Pt(200), Height: layout.Pt(100)})
	})
	if !strings.Contains(svg, ">Plan</text>") || len(conditions) != 0 {
		t.Errorf("the diagram is not painted: %v %s", conditions, svg)
	}
}
