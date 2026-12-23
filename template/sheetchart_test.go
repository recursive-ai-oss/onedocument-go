package template_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/template"
)

// A chart on a sheet of a workbook template plots the rows the data makes.
func TestSheetChartFollowsTheRows(t *testing.T) {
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
	// The workbook of the report's chart, with the chart put on its sheet.
	book, err := opc.OpenBytes(data("/word/embeddings/Microsoft_Excel_Worksheet1.xlsx"))
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	const rel = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	chart, err := book.Add("/xl/charts/chart1.xml", "application/vnd.openxmlformats-officedocument.drawingml.chart+xml", data("/word/charts/chart1.xml"))
	if err != nil {
		t.Fatal(err)
	}
	drawing, err := book.Add("/xl/drawings/drawing1.xml", "application/vnd.openxmlformats-officedocument.drawing+xml", []byte(
		`<xdr:wsDr xmlns:xdr="http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"/>`))
	if err != nil {
		t.Fatal(err)
	}
	from, err := drawing.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	from.Set(opc.Relationship{ID: "rId1", Type: rel + "chart", Target: "../charts/chart1.xml"})
	sheet := book.Part("/xl/worksheets/sheet1.xml")
	on, err := sheet.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	id := on.Add(rel+"drawing", drawing).ID
	if chart == nil {
		t.Fatal("no chart")
	}
	xml, err := sheet.Data()
	if err != nil {
		t.Fatal(err)
	}
	sheet.SetData([]byte(strings.Replace(string(xml), "</worksheet>", `<drawing xmlns:r="`+rel[:len(rel)-1]+`" r:id="`+id+`"/></worksheet>`, 1)))
	var file bytes.Buffer
	if _, err := book.WriteTo(&file); err != nil {
		t.Fatal(err)
	}

	tmpl, err := template.New(file.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	type line struct {
		Item            string
		Quantity, Price float64
	}
	var out bytes.Buffer
	if _, err := tmpl.Render(&out, map[string]any{"lines": []line{{"Ink", 2, 1}, {"Paper", 2, 2}, {"Pens", 1, 5}}}); err != nil {
		t.Fatal(err)
	}
	got := part(t, out.Bytes(), "/xl/charts/chart1.xml")
	for _, want := range []string{"Sheet1!$A$2:$A$4", "Sheet1!$B$2:$B$4", "<c:v>Paper</c:v>"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
}
