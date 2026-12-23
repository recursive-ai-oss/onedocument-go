package template_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/template"
)

// chartDeck is a slide with a title and the chart of the report example, whose
// workbook has a loop.
func chartDeck(t *testing.T, title string) []byte {
	t.Helper()
	source, err := opc.OpenFile("../examples/report/invoice.docx")
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	data := func(name string) []byte {
		b, err := source.Part(name).Data()
		if err != nil {
			t.Fatal(err)
		}
		return slices.Clone(b)
	}
	p := presentation.New()
	s, err := p.AddSlide(p.Layout("Title Only"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTitle(title); err != nil {
		t.Fatal(err)
	}
	pkg := p.Package()
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	book, err := pkg.Add("/ppt/embeddings/chart1.xlsx", source.Part("/word/embeddings/Microsoft_Excel_Worksheet1.xlsx").ContentType(), data("/word/embeddings/Microsoft_Excel_Worksheet1.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	chart, err := pkg.Add("/ppt/charts/chart1.xml", source.Part("/word/charts/chart1.xml").ContentType(), data("/word/charts/chart1.xml"))
	if err != nil {
		t.Fatal(err)
	}
	rels, err := chart.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rels.Set(opc.Relationship{ID: "rId1", Type: rel + "package", Target: "../embeddings/" + book.Name()[len("/ppt/embeddings/"):]})
	slide, err := s.Part().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	id := slide.Add(rel+"chart", chart).ID
	xml := s.Node().Child("http://schemas.openxmlformats.org/presentationml/2006/main", "cSld").Child("http://schemas.openxmlformats.org/presentationml/2006/main", "spTree")
	frame := fmt.Sprintf(`<p:graphicFrame><p:nvGraphicFramePr><p:cNvPr id="9" name="Chart"/><p:cNvGraphicFramePr/><p:nvPr/></p:nvGraphicFramePr><p:xfrm><a:off x="838200" y="1825625"/><a:ext cx="6120000" cy="2016000"/></p:xfrm><a:graphic><a:graphicData uri="http://schemas.openxmlformats.org/drawingml/2006/chart"><c:chart xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" xmlns:r="%s" r:id="%s"/></a:graphicData></a:graphic></p:graphicFrame>`, rel[:len(rel)-1], id)
	if err := s.SetShapeTree(strings.Replace(string(xml.XML()), "</p:spTree>", frame+"</p:spTree>", 1)); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := p.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSlideChartFollowsItsWorkbook(t *testing.T) {
	type line struct {
		Item            string
		Quantity, Price float64
	}
	data := map[string]any{
		"lines": []line{{"Ink", 2, 1}, {"Paper", 2, 2}, {"Pens", 1, 5}},
		"years": []int{2025, 2026},
	}
	// The chart alone holds tags; then the slide repeats, and each copy has a
	// filled chart of its own.
	for _, c := range []struct {
		title  string
		charts int
	}{{"Sales", 1}, {"{% for y in years scope=slide %}{{ y }}{% endfor %}", 2}} {
		title := c.title
		tmpl, err := template.New(chartDeck(t, title))
		if err != nil {
			t.Fatal(err)
		}
		if fields := tmpl.Fields(); !slices.Contains(fields, "lines.item") {
			t.Errorf("fields = %v", fields)
		}
		var out bytes.Buffer
		if _, err := tmpl.Render(&out, data); err != nil {
			t.Fatal(err)
		}
		pkg, err := opc.OpenBytes(out.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		charts := 0
		for part := range pkg.Parts() {
			if part.ContentType() != "application/vnd.openxmlformats-officedocument.drawingml.chart+xml" {
				continue
			}
			charts++
			b, err := part.Data()
			if err != nil {
				t.Fatal(err)
			}
			if got := string(b); !strings.Contains(got, "Sheet1!$A$2:$A$4") || !strings.Contains(got, "<c:v>Paper</c:v>") || strings.Contains(got, "{{") {
				t.Errorf("%s of %q is not filled: %s", part.Name(), title, got)
			}
		}
		if charts != c.charts {
			t.Errorf("%q: %d charts, want %d", title, charts, c.charts)
		}
		pkg.Close()
	}
}
