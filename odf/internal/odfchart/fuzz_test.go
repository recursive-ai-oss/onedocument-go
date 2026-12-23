package odfchart_test

import (
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/internal/odfchart"
)

// flat is a spreadsheet in one XML file that holds a chart object.
func flat(plot, table string) []byte {
	return []byte(`<office:document` + odf.Declarations() + ` xmlns:chart="` + odf.NSChart + `" office:version="1.3" ` +
		`office:mimetype="application/vnd.oasis.opendocument.text"><office:body><office:text><text:p><draw:frame><draw:object>` +
		`<office:document office:mimetype="application/vnd.oasis.opendocument.chart"><office:body><office:chart>` +
		`<chart:chart chart:class="chart:bar"><chart:plot-area>` + plot + `</chart:plot-area><table:table table:name="local-table">` +
		table + `</table:table></chart:chart></office:chart></office:body></office:document></draw:object></draw:frame></text:p>` +
		`</office:text></office:body></office:document>`)
}

func convert(t testing.TB, data []byte) (parts [][]byte, losses []odfchart.Loss) {
	p, err := odf.OpenBytes(data, odf.WithLimits(diag.Limits{MaxPartSize: 1 << 20}))
	if err != nil {
		return nil, nil
	}
	elements, err := p.Elements("body")
	if err != nil {
		return nil, nil
	}
	for _, body := range elements {
		for n := range body.Descendants() {
			if !n.Is(odf.NSDraw, "object") {
				continue
			}
			d, err := odfchart.Find(p, n)
			if err != nil || d == nil {
				continue
			}
			c, l := d.Convert(false)
			losses = append(losses, l...)
			if c != nil {
				parts = append(parts, c.XML)
			}
		}
	}
	return parts, losses
}

const seedSeries = `<chart:axis chart:dimension="x"><chart:categories table:cell-range-address="local-table.$A$2:.$A$3"/></chart:axis>` +
	`<chart:axis chart:dimension="y"/><chart:series chart:values-cell-range-address="local-table.$B$2:.$B$3" ` +
	`chart:label-cell-address="local-table.$B$1"><chart:data-point chart:repeated="2"/></chart:series>`

const seedTable = `<table:table-row><table:table-cell/><table:table-cell><text:p>Sales</text:p></table:table-cell></table:table-row>` +
	`<table:table-row><table:table-cell><text:p>North</text:p></table:table-cell>` +
	`<table:table-cell office:value-type="float" office:value="12"/></table:table-row>`

func FuzzConvert(f *testing.F) {
	f.Add(seedSeries, seedTable)
	f.Fuzz(func(t *testing.T, plot, table string) {
		parts, _ := convert(t, flat(plot, table))
		for _, x := range parts {
			if _, err := chart.Read(x); err != nil && len(x) < 1<<20 {
				t.Errorf("the part cannot be read: %v\n%s", err, x)
			}
		}
	})
}

func TestConvert(t *testing.T) {
	parts, losses := convert(t, flat(seedSeries, seedTable))
	if len(parts) != 1 || len(losses) != 0 {
		t.Fatalf("%d parts, losses %v", len(parts), losses)
	}
	c, err := chart.Read(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	s := c.Groups[0].Series[0]
	if c.Groups[0].Type != chart.Column || s.Name != "Sales" || s.Values.Numbers[0] != 12 || s.Categories.Strings[0] != "North" {
		t.Errorf("read %v %q %v %v", c.Groups[0].Type, s.Name, s.Values.Numbers, s.Categories.Strings)
	}
}

// A file that repeats one large value everywhere must not make a large part.
func TestConvertLimits(t *testing.T) {
	long := make([]byte, 1<<16)
	for i := range long {
		long[i] = 'a'
	}
	table := `<table:table-row table:number-rows-repeated="1000000"><table:table-cell table:number-columns-repeated="16000">` +
		`<text:p>` + string(long) + `</text:p></table:table-cell></table:table-row>`
	plot := ""
	for range 200 {
		plot += `<chart:series chart:values-cell-range-address="local-table.$A$1:.$XFD$1048576" ` +
			`chart:label-cell-address="local-table.$A$1:.$Z$100"><chart:data-point chart:repeated="1000000"/></chart:series>`
	}
	parts, losses := convert(t, flat(plot, table))
	if len(losses) == 0 {
		t.Error("no loss reported")
	}
	for _, x := range parts {
		if len(x) > 64<<20 {
			t.Errorf("a part of %d bytes", len(x))
		}
	}
}
