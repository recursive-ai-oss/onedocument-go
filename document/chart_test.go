package document_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func twoSeries() chart.Spec {
	return chart.Spec{Categories: chart.Texts("North", "South"), Description: `Sales "by" region`,
		Series: []chart.SeriesSpec{{Name: "2025", Values: chart.Numbers(12, 7)}, {Name: "2026", Values: chart.Numbers(14, 11)}}}
}

// embedded opens the one workbook embedded in a package.
func embedded(t *testing.T, pkg *opc.Package) *spreadsheet.Sheet {
	t.Helper()
	for p := range pkg.Parts() {
		if strings.HasSuffix(p.Name(), ".xlsx") {
			data, err := p.Data()
			if err != nil {
				t.Fatal(err)
			}
			wb, err := spreadsheet.OpenBytes(bytes.Clone(data))
			if err != nil {
				t.Fatal(err)
			}
			return wb.SheetAt(0)
		}
	}
	t.Fatal("no embedded workbook")
	return nil
}

func cells(s *spreadsheet.Sheet, refs ...string) string {
	var out []string
	for _, r := range refs {
		out = append(out, s.Cell(r).DisplayText())
	}
	return strings.Join(out, ",")
}

func TestChart(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, err := body.AddParagraph("Before ")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddChart(twoSeries()); err != nil {
		t.Fatal(err)
	}
	if got := cells(embedded(t, d.Package()), "A1", "B1", "C1", "A2", "B2", "C3"); got != ",2025,2026,North,12,11" {
		t.Error(got)
	}
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	d, err = document.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	charts, err := d.Charts()
	if err != nil || len(charts) != 1 || charts[0].Name() != "Chart 1" {
		t.Fatal(charts, err)
	}
	if err := charts[0].Edit(func(e *chart.Editor) error {
		if err := e.SetCategories(chart.Texts("N", "S", "E")); err != nil {
			return err
		}
		if err := e.SetSeries(0, chart.SeriesSpec{Name: "Old", Values: chart.Numbers(1, 2, 3)}); err != nil {
			return err
		}
		return e.AddSeries(chart.SeriesSpec{Name: "New", Values: chart.Numbers(4, 5, 6)})
	}); err != nil {
		t.Fatal(err)
	}
	if got := cells(embedded(t, d.Package()), "B1", "D1", "A2", "A4", "B4", "C2", "D4"); got != "Old,New,N,E,3,14,6" {
		t.Error(got)
	}
	c, err := charts[0].Read()
	if err != nil {
		t.Fatal(err)
	}
	s := c.Groups[0].Series
	if len(s) != 3 || s[0].Values.Ref != "Sheet1!$B$2:$B$4" || s[1].Categories.Ref != "Sheet1!$A$2:$A$4" ||
		s[2].Values.Ref != "Sheet1!$D$2:$D$4" || s[2].NameRef != "Sheet1!$D$1" || s[2].Categories.Texts[2] != "E" {
		t.Errorf("%+v %+v %+v", s[0].Values, s[1].Categories, s[2])
	}
	// Categories of one series alone leave those the others share.
	if err := charts[0].Edit(func(e *chart.Editor) error {
		return e.SetSeries(1, chart.SeriesSpec{Categories: chart.Texts("x", "y", "z")})
	}); err != nil {
		t.Fatal(err)
	}
	if got := cells(embedded(t, d.Package()), "A2", "E2"); got != "N,x" {
		t.Error(got)
	}
	// Fewer points leave no old values behind in the workbook.
	if err := charts[0].Edit(func(e *chart.Editor) error {
		return e.SetSeries(0, chart.SeriesSpec{Values: chart.Numbers(9)})
	}); err != nil {
		t.Fatal(err)
	}
	if got := cells(embedded(t, d.Package()), "B2", "B3", "B4"); got != "9,," {
		t.Error(got)
	}
	if err := charts[0].Edit(func(e *chart.Editor) error {
		return e.SetSeries(0, chart.SeriesSpec{Values: chart.Ref("A1:A2")})
	}); err == nil {
		t.Error("a document has no cells to refer to")
	}
	if err := charts[0].Remove(); err != nil {
		t.Fatal(err)
	}
	for p := range d.Package().Parts() {
		if strings.Contains(p.Name(), "chart") || strings.Contains(p.Name(), "embedding") {
			t.Error("left behind:", p.Name())
		}
	}
	out.Reset()
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if d, err = document.OpenBytes(out.Bytes()); err != nil {
		t.Fatal(err)
	}
	if list, err := d.Charts(); err != nil || len(list) != 0 {
		t.Error(list, err)
	}
}

func TestChartNames(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, err := body.AddParagraph("")
	if err != nil {
		t.Fatal(err)
	}
	spec := twoSeries()
	spec.Name, spec.Description = "a\x00<\"b", "\x01]]>"
	c, err := p.AddChart(spec)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	if _, err := document.OpenBytes(out.Bytes()); err != nil || !strings.HasSuffix(c.Name(), `<"b`) {
		t.Error(c.Name(), err)
	}
}

func ExampleParagraph_AddChart() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		fmt.Println(err)
		return
	}
	p, err := body.AddParagraph("")
	if err != nil {
		fmt.Println(err)
		return
	}
	c, err := p.AddChart(chart.Spec{
		Type:       chart.Pie,
		Categories: chart.Texts("Online", "Shops"),
		Series:     []chart.SeriesSpec{{Name: "Share", Values: chart.Numbers(60, 40)}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	read, err := c.Read()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(c.Name(), read.Groups[0].Type, read.Groups[0].Series[0].Values.Numbers)
	// Output: Chart 1 pie [60 40]
}

func TestChartParagraphAndSize(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, err := body.AddParagraph("before ")
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.AddChart(chart.Spec{Series: []chart.SeriesSpec{{Values: chart.Numbers(1, 2)}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Paragraph().Text(); got != p.Text() {
		t.Error(got)
	}
	if err := c.SetSize(1000000, 2000000); err != nil {
		t.Fatal(err)
	}
	if w, h := c.Size(); w != 1000000 || h != 2000000 {
		t.Error(w, h)
	}
	if err := c.SetSize(-1, 1); err == nil {
		t.Error("a negative size")
	}
}
