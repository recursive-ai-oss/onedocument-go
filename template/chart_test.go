package template_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/template"
)

// The template of the report example holds a chart whose workbook has a loop.
func TestWordChartFollowsItsWorkbook(t *testing.T) {
	tmpl, err := template.Open("../examples/report/invoice.docx")
	if err != nil {
		t.Fatal(err)
	}
	if fields := tmpl.Fields(); !slices.Contains(fields, "lines.item") {
		t.Errorf("fields = %v", fields)
	}
	type line struct {
		Item            string
		Quantity, Price float64
	}
	// Twice from one template: the second sees nothing of the first.
	for _, names := range [][]string{{"Ink", "Paper", "Pens"}, {"Chalk <b> & co"}} {
		var lines []line
		for i, n := range names {
			lines = append(lines, line{n, 2, float64(i + 1)})
		}
		var out bytes.Buffer
		if _, err := tmpl.Render(&out, map[string]any{"lines": lines}); err != nil {
			t.Fatal(err)
		}
		doc := part(t, out.Bytes(), "/word/charts/chart1.xml")
		last := "$" + string(rune('1'+len(names)))
		for _, want := range []string{"Sheet1!$A$2:$A" + last, "Sheet1!$B$2:$B" + last} {
			// A range of one cell may be written as the cell.
			if len(names) > 1 && !strings.Contains(doc, want) {
				t.Errorf("%d lines: no %s in %s", len(names), want, doc)
			}
		}
		if strings.Contains(doc, "{%") || strings.Contains(doc, "{{") || strings.Contains(doc, "<b>") {
			t.Errorf("a tag or unescaped markup in %s", doc)
		}
		if got := strings.Count(doc, "<c:pt "); got != 2*len(names)+1 {
			t.Errorf("%d lines: %d cached points", len(names), got)
		}
		book := part(t, out.Bytes(), "/word/embeddings/Microsoft_Excel_Worksheet1.xlsx")
		if strings.Contains(book, "filledchart") {
			t.Error("the copy of the chart is left in the workbook")
		}
	}
}

func part(t *testing.T, file []byte, name string) string {
	t.Helper()
	pkg, err := opc.OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	defer pkg.Close()
	p := pkg.Part(name)
	if p == nil {
		t.Fatalf("no part %s", name)
	}
	data, err := p.Data()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
