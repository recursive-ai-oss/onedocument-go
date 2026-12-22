package smartart_test

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/smartart"
)

const namespaces = `xmlns:dgm="http://schemas.openxmlformats.org/drawingml/2006/diagram" ` +
	`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`

func point(id int, typ, text string) string {
	body := `<a:p><a:endParaRPr lang="en-US"/></a:p>`
	if text != "" {
		body = `<a:p><a:r><a:t>` + text + `</a:t></a:r></a:p>`
	}
	return `<dgm:pt modelId="` + strconv.Itoa(id) + `" type="` + typ + `"><dgm:prSet/><dgm:spPr/>` +
		`<dgm:t><a:bodyPr/><a:lstStyle/>` + body + `</dgm:t></dgm:pt>`
}

// model builds a data model in which node i+1 is a child of parent(i).
func model(texts []string, parent func(int) int) string {
	var points, links strings.Builder
	points.WriteString(point(0, "doc", ""))
	for i, text := range texts {
		id := i + 1
		points.WriteString(point(id, "node", text))
		links.WriteString(`<dgm:cxn modelId="` + strconv.Itoa(1_000_000+id) + `" srcId="` + strconv.Itoa(parent(i)) +
			`" destId="` + strconv.Itoa(id) + `" srcOrd="` + strconv.Itoa(i) + `" destOrd="0"/>`)
	}
	return `<dgm:dataModel ` + namespaces + `><dgm:ptLst>` + points.String() + `</dgm:ptLst><dgm:cxnLst>` +
		links.String() + `</dgm:cxnLst></dgm:dataModel>`
}

func data(texts ...string) string { return model(texts, func(int) int { return 0 }) }

func chain(n int) string { return model(make([]string, n), func(i int) int { return i }) }

func definition(body string) string {
	return `<dgm:layoutDef ` + namespaces + `><dgm:layoutNode name="diagram">` + body + `</dgm:layoutNode></dgm:layoutDef>`
}

// rowLayout is a row of boxes with gaps of half a box.
var rowLayout = definition(`<dgm:alg type="lin"/><dgm:constrLst>` +
	`<dgm:constr type="w" for="ch" ptType="node" refType="w"/>` +
	`<dgm:constr type="h" for="ch" ptType="node" refType="w" refFor="ch" refPtType="node" fact="0.5"/>` +
	`<dgm:constr type="w" for="ch" ptType="sibTrans" refType="w" refFor="ch" refPtType="node" fact="0.5"/>` +
	`<dgm:constr type="primFontSz" for="ch" ptType="node" op="equ" val="65"/></dgm:constrLst>` +
	`<dgm:forEach axis="ch" ptType="node"><dgm:layoutNode name="node"><dgm:alg type="tx"/>` +
	`<dgm:shape type="rect"/><dgm:presOf axis="desOrSelf" ptType="node"/></dgm:layoutNode>` +
	`<dgm:forEach axis="followSib" ptType="sibTrans" cnt="1"><dgm:layoutNode name="space">` +
	`<dgm:alg type="sp"/></dgm:layoutNode></dgm:forEach></dgm:forEach>`)

func drawingOf(texts ...string) string {
	var b strings.Builder
	for _, text := range texts {
		b.WriteString(`<dsp:sp modelId="1"><dsp:spPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="127000" cy="127000"/>` +
			`</a:xfrm><a:prstGeom prst="rect"/></dsp:spPr><dsp:txBody><a:bodyPr/><a:p><a:r><a:rPr sz="1200"/><a:t>` +
			text + `</a:t></a:r></a:p></dsp:txBody></dsp:sp>`)
	}
	return `<dsp:drawing xmlns:dsp="http://schemas.microsoft.com/office/drawing/2008/diagram" ` + namespaces +
		`><dsp:spTree>` + b.String() + `</dsp:spTree></dsp:drawing>`
}

func parts(data, layout string) smartart.Parts {
	return smartart.Parts{Data: []byte(data), Layout: []byte(layout)}
}
