package document_test

import (
	"slices"
	"strconv"
	"testing"

	"recursiveai.org/go/onedocument/diag"
)

// Each style of a chain takes from at most 64, so that resolving all of them
// does not take the square of their number.
func TestStyleChainIsBounded(t *testing.T) {
	styles := `<w:style w:type="paragraph" w:styleId="s0"><w:name w:val="s0"/><w:rPr><w:b/></w:rPr></w:style>`
	for i := 1; i < 100; i++ {
		id, base := "s"+strconv.Itoa(i), "s"+strconv.Itoa(i-1)
		styles += `<w:style w:type="paragraph" w:styleId="` + id + `"><w:name w:val="` + id + `"/><w:basedOn w:val="` + base + `"/></w:style>`
	}
	body := ""
	for _, id := range []string{"s63", "s99"} {
		body += `<w:p><w:pPr><w:pStyle w:val="` + id + `"/></w:pPr><w:r><w:t>x</w:t></w:r></w:p>`
	}
	d := open(t, parts(t, map[string]string{"body": body, "styles": styles}))
	var bold []bool
	for _, p := range paragraphs(t, d) {
		for r := range p.Runs() {
			bold = append(bold, r.Format().Bold)
		}
	}
	if !slices.Equal(bold, []bool{true, false}) {
		t.Errorf("bold of the 64th and the 100th style: %v", bold)
	}
	if !slices.ContainsFunc(d.Defects(), func(x diag.Defect) bool { return x.Code == "docx.style-too-deep" }) {
		t.Errorf("no defect: %v", d.Defects())
	}
}
