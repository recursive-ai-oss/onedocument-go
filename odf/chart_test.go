package odf_test

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/odf/ods"
	"recursiveai.org/go/onedocument/odf/odt"
	"recursiveai.org/go/onedocument/opc"
)

// chartFrame is a frame with a chart of two series of bars over the range
// table.A1:C3.
func chartFrame(table string) string {
	series := func(column string) string {
		return `<chart:series chart:values-cell-range-address="` + table + `.` + column + `2:` + table + `.` + column + `3" ` +
			`chart:label-cell-address="` + table + `.` + column + `1"/>`
	}
	row := func(cells ...string) string {
		out := "<table:table-row>"
		for _, c := range cells {
			if strings.ContainsAny(c, "0123456789") {
				out += `<table:table-cell office:value-type="float" office:value="` + c + `"><text:p>` + c + `</text:p></table:table-cell>`
			} else {
				out += `<table:table-cell office:value-type="string"><text:p>` + c + `</text:p></table:table-cell>`
			}
		}
		return out + "</table:table-row>"
	}
	return `<draw:frame draw:name="Sales" svg:x="1cm" svg:y="1cm" svg:width="10cm" svg:height="6cm"><draw:object>` +
		`<office:document office:mimetype="application/vnd.oasis.opendocument.chart"><office:body><office:chart>` +
		`<chart:chart chart:class="chart:bar"><chart:title><text:p>Sales &amp; costs</text:p></chart:title><chart:plot-area>` +
		`<chart:axis chart:dimension="x"><chart:categories table:cell-range-address="` + table + `.A2:` + table + `.A3"/></chart:axis>` +
		`<chart:axis chart:dimension="y"/>` + series("B") + series("C") + `</chart:plot-area><table:table table:name="local-table">` +
		row("", "Sales", "Cost") + row("North", "12", "7") + row("South", "15", "9") +
		`</table:table></chart:chart></office:chart></office:body></office:document></draw:object></draw:frame>`
}

func flatDocument(t *testing.T, kind, body string) *odf.Package {
	t.Helper()
	p, err := odf.OpenBytes([]byte(`<office:document` + odf.Declarations() + ` xmlns:chart="` + odf.NSChart +
		`" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.` + kind + `"><office:body><office:` + kind + `>` +
		body + `</office:` + kind + `></office:body></office:document>`))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// wantChart checks that the package holds the one chart, with the references.
func wantChart(t *testing.T, pkg *opc.Package, ref string) {
	t.Helper()
	charts, err := chart.Find(pkg)
	if err != nil || len(charts) != 1 {
		t.Fatalf("%d charts, %v", len(charts), err)
	}
	c := charts[0].Chart
	if c.Title == nil || c.Title.Text != "Sales & costs" || len(c.Groups) != 1 || c.Groups[0].Type != chart.Column {
		t.Fatalf("title %+v, groups %d", c.Title, len(c.Groups))
	}
	series := c.Groups[0].Series
	if len(series) != 2 {
		t.Fatalf("%d series", len(series))
	}
	equal := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	s := series[1]
	if s.Name != "Cost" || !slices.EqualFunc(s.Values.Numbers, []float64{7, 9}, equal) ||
		!slices.Equal(s.Categories.Texts, []string{"North", "South"}) || s.Values.Ref != ref {
		t.Errorf("series %q %v %v %q", s.Name, s.Values.Numbers, s.Categories.Texts, s.Values.Ref)
	}
}

func TestChartInText(t *testing.T) {
	frame := strings.Replace(chartFrame("local-table"), "<draw:frame", `<draw:frame text:anchor-type="as-char"`, 1)
	d, losses, err := odt.Convert(flatDocument(t, "text", "<text:p>"+frame+"</text:p>"))
	if err != nil || !losses.Lossless() {
		t.Fatal(err, losses.Losses())
	}
	wantChart(t, d.Package(), "Sheet1!$C$2:$C$3")

	var out bytes.Buffer
	if _, err := odt.Write(&out, d); err != nil {
		t.Fatal(err)
	}
	p, err := odf.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if !p.Has("Object 1/content.xml") {
		t.Fatal("no chart object was written")
	}
	if d, _, err = odt.Convert(p); err != nil {
		t.Fatal(err)
	}
	wantChart(t, d.Package(), "Sheet1!$C$2:$C$3")

	// The flat form holds the chart document itself.
	var flat bytes.Buffer
	if _, err := p.WriteFlatTo(&flat); err != nil {
		t.Fatal(err)
	}
	if p, err = odf.OpenBytes(flat.Bytes()); err != nil {
		t.Fatal(err)
	}
	if d, _, err = odt.Convert(p); err != nil {
		t.Fatal(err)
	}
	wantChart(t, d.Package(), "Sheet1!$C$2:$C$3")
}

func TestChartInSpreadsheet(t *testing.T) {
	cell := func(v string) string {
		if strings.ContainsAny(v, "0123456789") {
			return `<table:table-cell office:value-type="float" office:value="` + v + `"/>`
		}
		return `<table:table-cell office:value-type="string"><text:p>` + v + `</text:p></table:table-cell>`
	}
	sheet := `<table:table table:name="Data"><table:shapes>` + chartFrame("Data") + `</table:shapes>` +
		`<table:table-row>` + cell("") + cell("Sales") + cell("Cost") + `</table:table-row>` +
		`<table:table-row>` + cell("North") + cell("12") + cell("7") + `</table:table-row>` +
		`<table:table-row>` + cell("South") + cell("15") + cell("9") + `</table:table-row></table:table>`
	wb, _, err := ods.Convert(flatDocument(t, "spreadsheet", sheet))
	if err != nil {
		t.Fatal(err)
	}
	wantChart(t, wb.Package(), "Data!$C$2:$C$3")

	var out bytes.Buffer
	if _, err := ods.Write(&out, wb); err != nil {
		t.Fatal(err)
	}
	p, err := odf.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	content, err := p.Read("Object 1/content.xml")
	if err != nil || !strings.Contains(string(content), `chart:values-cell-range-address="Data.$C$2:Data.$C$3"`) {
		t.Fatal("the chart does not name the cells of the sheet", err)
	}
	if wb, _, err = ods.Convert(p); err != nil {
		t.Fatal(err)
	}
	wantChart(t, wb.Package(), "Data!$C$2:$C$3")
}

func TestChartInPresentation(t *testing.T) {
	deck, _, err := odp.Convert(flatDocument(t, "presentation", "<draw:page>"+chartFrame("local-table")+"</draw:page>"))
	if err != nil {
		t.Fatal(err)
	}
	wantChart(t, deck.Package(), "Sheet1!$C$2:$C$3")

	var out bytes.Buffer
	if _, err := odp.Write(&out, deck); err != nil {
		t.Fatal(err)
	}
	p, err := odf.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if deck, _, err = odp.Convert(p); err != nil {
		t.Fatal(err)
	}
	wantChart(t, deck.Package(), "Sheet1!$C$2:$C$3")
}

// A sheet whose name has a hyphen is quoted in the formulas of the chart: a
// reader takes the hyphen for a minus otherwise.
func TestChartOfAQuotedSheet(t *testing.T) {
	for name, want := range map[string]string{
		"Data": "Data!", "North-South": "'North-South'!", "R2C3": "'R2C3'!", "AB12": "'AB12'!", "true": "'true'!",
	} {
		table := want[:len(want)-1]
		sheet := `<table:table table:name="` + name + `"><table:shapes>` + chartFrame(table) + `</table:shapes>` +
			`<table:table-row><table:table-cell/></table:table-row></table:table>`
		wb, _, err := ods.Convert(flatDocument(t, "spreadsheet", sheet))
		if err != nil {
			t.Fatal(err)
		}
		charts, err := chart.Find(wb.Package())
		if err != nil || len(charts) != 1 {
			t.Fatalf("%s: %d charts, %v", name, len(charts), err)
		}
		if got := charts[0].Chart.Groups[0].Series[0].Values.Ref; got != want+"$B$2:$B$3" {
			t.Errorf("%s: values from %q", name, got)
		}
	}
}

// Columns set one behind another stay so through OpenDocument.
func TestChartColumnsInDepth(t *testing.T) {
	frame := strings.Replace(chartFrame("local-table"), "<chart:plot-area>",
		`<chart:plot-area chart:style-name="deep">`, 1)
	frame = strings.Replace(frame, "<office:body><office:chart>", `<office:automatic-styles><style:style style:name="deep" style:family="chart">`+
		`<style:chart-properties chart:three-dimensional="true" chart:deep="true"/></style:style></office:automatic-styles><office:body><office:chart>`, 1)
	deck, _, err := odp.Convert(flatDocument(t, "presentation", "<draw:page>"+frame+"</draw:page>"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(pkg *opc.Package) {
		t.Helper()
		charts, err := chart.Find(pkg)
		if err != nil || len(charts) != 1 {
			t.Fatalf("%d charts, %v", len(charts), err)
		}
		data := string(charts[0].Chart.Bytes())
		for _, want := range []string{"<c:bar3DChart>", `<c:grouping val="standard"/>`, "<c:serAx>"} {
			if !strings.Contains(data, want) {
				t.Errorf("no %s", want)
			}
		}
	}
	check(deck.Package())
	var out bytes.Buffer
	if _, err := odp.Write(&out, deck); err != nil {
		t.Fatal(err)
	}
	p, err := odf.OpenBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if deck, _, err = odp.Convert(p); err != nil {
		t.Fatal(err)
	}
	check(deck.Package())
}
