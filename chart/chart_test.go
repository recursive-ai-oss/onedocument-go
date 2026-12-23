package chart_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

const namespaces = `xmlns:c="http://schemas.openxmlformats.org/drawingml/2006/chart" ` +
	`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`

func points(values []string) string {
	var b strings.Builder
	b.WriteString(`<c:ptCount val="` + strconv.Itoa(len(values)) + `"/>`)
	for i, v := range values {
		if v != "" {
			b.WriteString(`<c:pt idx="` + strconv.Itoa(i) + `"><c:v>` + v + `</c:v></c:pt>`)
		}
	}
	return b.String()
}

// series is a series of column B against the names in column A.
func series(i int, extra string, values ...string) string {
	n := strconv.Itoa(i)
	return `<c:ser><c:idx val="` + n + `"/><c:order val="` + n + `"/><c:tx><c:strRef><c:f>Data!$B$1</c:f><c:strCache>` +
		points([]string{"Series " + n}) + `</c:strCache></c:strRef></c:tx>` + extra +
		`<c:cat><c:strRef><c:f>Data!$A$2:$A$5</c:f><c:strCache>` + points([]string{"North", "South", "East", "West"}) +
		`</c:strCache></c:strRef></c:cat><c:val><c:numRef><c:f>Data!$B$2:$B$5</c:f><c:numCache>` + points(values) +
		`</c:numCache></c:numRef></c:val></c:ser>`
}

const axes = `<c:catAx><c:axId val="1"/><c:scaling/><c:axPos val="b"/><c:crossAx val="2"/></c:catAx>` +
	`<c:valAx><c:axId val="2"/><c:scaling><c:max val="100"/><c:min val="0"/></c:scaling><c:axPos val="l"/><c:crossAx val="1"/></c:valAx>`

// manual places an inner plot area of 320 by 240 points at (40, 30) in a
// chart of 400 by 300.
const manual = `<c:layout><c:manualLayout><c:layoutTarget val="inner"/><c:xMode val="edge"/><c:yMode val="edge"/>` +
	`<c:x val="0.1"/><c:y val="0.1"/><c:w val="0.8"/><c:h val="0.8"/></c:manualLayout></c:layout>`

func classic(plot, rest string) []byte {
	return []byte(`<c:chartSpace ` + namespaces + `><c:chart><c:plotArea>` + manual + plot + `</c:plotArea>` + rest + `</c:chart></c:chartSpace>`)
}

func group(name, settings, series string) string {
	return "<c:" + name + ">" + settings + series + `<c:axId val="1"/><c:axId val="2"/></c:` + name + ">"
}

const red = `<c:spPr><a:solidFill><a:srgbClr val="FF0000"/></a:solidFill></c:spPr>`

func columns() []byte {
	return classic(group("barChart", "", series(0, red, "20", "80", "", "100"))+axes, `<c:legend/>`)
}

func read(t testing.TB, data []byte) *chart.Chart {
	t.Helper()
	c, err := chart.Read(data)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// filled returns the boxes painted in a colour.
func filled(d *chart.Drawing, r, g, b uint8) []chart.Rect {
	var out []chart.Rect
	for _, it := range d.Items {
		if it.Fill != nil && it.Fill.Color.R == r && it.Fill.Color.G == g && it.Fill.Color.B == b {
			box := it.Path.Bounds()
			for _, v := range []*float64{&box.X, &box.Y, &box.Width, &box.Height} {
				*v = math.Round(*v*100) / 100
			}
			out = append(out, box)
		}
	}
	return out
}

func texts(d *chart.Drawing) []string {
	var out []string
	for _, it := range d.Items {
		if it.Text != nil {
			out = append(out, it.Text.Text)
		}
	}
	return out
}

func TestRead(t *testing.T) {
	c := read(t, columns())
	s := c.Groups[0].Series[0]
	if c.Groups[0].Type != chart.Column || s.Name != "Series 0" || s.Categories.Strings[3] != "West" {
		t.Fatalf("read %+v %+v", c.Groups[0], s)
	}
	if v := s.Values.Numbers; len(v) != 4 || v[1] != 80 || !math.IsNaN(v[2]) || s.Values.Ref != "Data!$B$2:$B$5" {
		t.Fatalf("values %v", v)
	}
	if len(c.Axes) != 2 || c.Axes[1].Max.Value != 100 {
		t.Fatalf("axes %+v", c.Axes)
	}
}

func TestReadStrict(t *testing.T) {
	data := strings.NewReplacer("http://schemas.openxmlformats.org/drawingml/2006/", "http://purl.oclc.org/ooxml/drawingml/").Replace(string(columns()))
	c := read(t, []byte(data))
	if len(c.Groups) != 1 || len(c.Axes) != 2 || c.Groups[0].Series[0].Format == nil {
		t.Fatalf("strict chart read as %d groups, %d axes", len(c.Groups), len(c.Axes))
	}
}

func TestReadRefused(t *testing.T) {
	many := func(n int, s string) string { return strings.Repeat(s, n) }
	for _, tc := range []struct {
		name, data string
		want       error
	}{
		{"not XML", "<c:chartSpace", diag.ErrFormat},
		{"another root", "<a/>", diag.ErrFormat},
		{"points", string(classic(group("barChart", "", `<c:ser><c:val><c:numLit><c:ptCount val="4000000000"/></c:numLit></c:val></c:ser>`), "")), diag.ErrLimit},
		{"point index", string(classic(group("barChart", "", `<c:ser><c:val><c:numLit><c:pt idx="999999999"><c:v>1</c:v></c:pt></c:numLit></c:val></c:ser>`), "")), diag.ErrLimit},
		{"series", string(classic(group("barChart", "", many(5000, "<c:ser/>")), "")), diag.ErrLimit},
		{"groups", string(classic(many(100, "<c:barChart/>"), "")), diag.ErrLimit},
		{"axes", string(classic(many(100, "<c:valAx/>"), "")), diag.ErrLimit},
		{"items", string(classic(group("barChart", "", "<c:ser>"+many(11000, "<c:dPt/>")+"</c:ser>"), "")), diag.ErrLimit},
	} {
		if _, err := chart.Read([]byte(tc.data)); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestScaleAxis(t *testing.T) {
	for _, tc := range []struct {
		lo, hi, min, max, unit float64
	}{
		{0, 100, 0, 120, 20},
		{991, 1003, 984, 1004, 2},
		{-97, -3, -120, 0, 20},
		{3, 420, 0, 450, 50},
		{5, 5, 0, 6, 1},
		{0, 0, 0, 1, 0.1},
	} {
		s := chart.ScaleAxis(nil, tc.lo, tc.hi, false)
		if s.Min != tc.min || s.Max != tc.max || s.MajorUnit != tc.unit {
			t.Errorf("%v to %v: %v to %v by %v", tc.lo, tc.hi, s.Min, s.Max, s.MajorUnit)
		}
	}
	log := &chart.Axis{}
	log.LogBase.Value, log.LogBase.Set = 10, true
	if got := chart.ScaleAxis(log, 3, 420, false).Ticks(); !slices.Equal(got, []float64{1, 10, 100, 1000}) {
		t.Errorf("log ticks %v", got)
	}
	for _, v := range [][2]float64{{math.Inf(-1), math.Inf(1)}, {-1e308, 1e308}, {1e-320, 2e-320}, {1e307, 1e307}} {
		if s := chart.ScaleAxis(nil, v[0], v[1], false); !(s.Max > s.Min) || len(s.Ticks()) > 1001 {
			t.Errorf("%v: %+v", v, s)
		}
	}
}

func TestLabelSkip(t *testing.T) {
	for _, tc := range []struct {
		count, want int
		slot, label float64
	}{{12, 1, 30, 30}, {12, 2, 20, 30}, {200, 12, 3, 34}, {1, 1, 1, 50}, {5, 5, 0, 10}} {
		if got := chart.LabelSkip(tc.count, tc.slot, tc.label); got != tc.want {
			t.Errorf("LabelSkip(%d, %v, %v) = %d, want %d", tc.count, tc.slot, tc.label, got, tc.want)
		}
	}
}

func TestLayoutColumns(t *testing.T) {
	d := read(t, columns()).Layout(400*layout.Point, 300*layout.Point)
	// A slot of 80 points holds a column and a gap of one and a half columns.
	// The legend key, painted last, is the fourth box.
	want := []chart.Rect{{X: 64, Y: 222, Width: 32, Height: 48}, {X: 144, Y: 78, Width: 32, Height: 192}, {X: 304, Y: 30, Width: 32, Height: 240}}
	if got := filled(d, 0xff, 0, 0); len(got) != 4 || !slices.Equal(got[:3], want) {
		t.Errorf("columns %v", got)
	}
	if d.PlotArea != (chart.Rect{X: 40, Y: 30, Width: 320, Height: 240}) || d.Legend == nil || d.Title != nil {
		t.Errorf("plot %v legend %v", d.PlotArea, d.Legend)
	}
	for _, s := range []string{"North", "West", "0", "100", "Series 0"} {
		if !slices.Contains(texts(d), s) {
			t.Errorf("no text %q in %v", s, texts(d))
		}
	}
	for _, size := range [][2]float64{{0, 10}, {-1, -1}, {math.NaN(), 10}, {math.Inf(1), 10}} {
		if d := read(t, columns()).Layout(layout.Pt(size[0]), layout.Pt(size[1])); len(d.Items) != 0 {
			t.Errorf("%v: drew %d items", size, len(d.Items))
		}
	}
}

// Every classic type and extended layout draws its series.
func TestLayoutEveryType(t *testing.T) {
	two := series(0, "", "20", "80", "50", "100") + series(1, "", "60", "40", "90", "10")
	labels := `<c:dLbls><c:showVal val="1"/></c:dLbls>`
	trend := `<c:trendline><c:trendlineType val="poly"/><c:dispEq val="1"/></c:trendline>` +
		`<c:errBars><c:errValType val="stdDev"/><c:val val="1"/></c:errBars>`
	plots := map[string]string{
		"bar":      group("barChart", `<c:barDir val="bar"/><c:grouping val="stacked"/>`, two+labels) + axes,
		"line":     group("lineChart", `<c:grouping val="percentStacked"/><c:marker val="1"/>`, two+labels) + axes,
		"area":     group("areaChart", `<c:grouping val="stacked"/>`, two+labels) + axes,
		"pie":      group("pieChart", "", series(0, "", "1", "2", "3", "4")+labels),
		"doughnut": group("doughnutChart", "", two),
		"ofPie":    group("ofPieChart", `<c:ofPieType val="bar"/>`, series(0, "", "8", "4", "2", "1")+labels),
		"scatter":  group("scatterChart", `<c:scatterStyle val="smoothMarker"/>`, series(0, trend, "20", "80", "50", "100")) + axes,
		"bubble":   group("bubbleChart", "", two) + axes,
		"radar":    group("radarChart", `<c:radarStyle val="filled"/>`, two) + axes,
		"stock":    group("stockChart", `<c:hiLowLines/><c:upDownBars/>`, two+two) + axes,
		"surface":  group("surfaceChart", "", two) + axes,
		"3-D":      group("bar3DChart", "", two) + axes,
		"trend":    group("barChart", "", series(0, trend, "20", "80", "50", "100")) + axes,
	}
	for name, plot := range plots {
		c := read(t, classic(plot, `<c:legend/><c:title/>`))
		d := c.Layout(400*layout.Point, 300*layout.Point)
		if len(d.Items) < 8 || d.Title == nil || d.Legend == nil {
			t.Errorf("%s: %d items", name, len(d.Items))
		}
		finite(t, name, d)
	}
	for _, id := range []string{"waterfall", "sunburst", "treemap", "clusteredColumn", "boxWhisker", "funnel", "regionMap", "novel"} {
		c := read(t, extended(id))
		d := c.Layout(400*layout.Point, 300*layout.Point)
		if len(d.Items) < 3 || d.Title == nil {
			t.Errorf("%s: %d items", id, len(d.Items))
		}
		finite(t, id, d)
	}
}

func finite(t *testing.T, name string, d *chart.Drawing) {
	t.Helper()
	for _, it := range d.Items {
		var box chart.Rect
		if it.Text != nil {
			box = it.Text.Bounds()
		} else {
			box = it.Path.Bounds()
		}
		for _, v := range []float64{box.X, box.Y, box.Width, box.Height} {
			if math.IsNaN(v) || math.Abs(v) > 2000 {
				t.Errorf("%s: item out of place: %+v %+v", name, box, it.Text)
				return
			}
		}
	}
}

func extended(layout string) []byte {
	lvl := func(values ...string) string {
		out := `<cx:lvl ptCount="` + strconv.Itoa(len(values)) + `">`
		for i, v := range values {
			out += `<cx:pt idx="` + strconv.Itoa(i) + `">` + v + `</cx:pt>`
		}
		return out + `</cx:lvl>`
	}
	extra := ""
	if layout == "clusteredColumn" {
		extra = `<cx:series layoutId="paretoLine" ownerIdx="0"/>`
	}
	return []byte(`<cx:chartSpace xmlns:cx="http://schemas.microsoft.com/office/drawing/2014/chartex" ` +
		`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><cx:chartData><cx:data id="0">` +
		`<cx:strDim type="cat"><cx:f>Data!$A$2:$A$5</cx:f>` + lvl("Oslo", "Bergen", "Lyon", "Paris") + lvl("Norway", "Norway", "France", "France") +
		`</cx:strDim><cx:numDim type="val"><cx:f>Data!$B$2:$B$5</cx:f>` + lvl("5", "3", "4", "9") + `</cx:numDim></cx:data></cx:chartData>` +
		`<cx:chart><cx:title/><cx:plotArea><cx:plotAreaRegion><cx:series layoutId="` + layout + `"><cx:dataLabels><cx:visibility value="1"/></cx:dataLabels>` +
		`<cx:dataId val="0"/></cx:series>` + extra + `</cx:plotAreaRegion><cx:axis id="0"><cx:catScaling/><cx:tickLabels/></cx:axis>` +
		`<cx:axis id="1"><cx:valScaling/><cx:tickLabels/></cx:axis></cx:plotArea></cx:chart></cx:chartSpace>`)
}

type cells map[string][][]any

func (c cells) RangeValues(f string) ([][]any, bool) { v, ok := c[f]; return v, ok }

// What a few bytes can ask for stays in proportion to them: series and
// categories are not multiplied together.
func TestLayoutLarge(t *testing.T) {
	long := `<c:ser><c:val><c:numLit><c:ptCount val="200000"/></c:numLit></c:val>` +
		`<c:trendline><c:trendlineType val="movingAvg"/><c:period val="255"/></c:trendline></c:ser>`
	short := strings.Repeat(`<c:ser><c:val><c:numLit><c:ptCount val="1"/><c:pt idx="0"><c:v>1</c:v></c:pt></c:numLit></c:val></c:ser>`, 4000)
	for _, name := range []string{"barChart", "lineChart", "areaChart"} {
		for _, grouping := range []string{"standard", "stacked"} {
			d := read(t, classic(group(name, `<c:grouping val="`+grouping+`"/>`, long+short)+axes, `<c:legend/>`)).Layout(400*layout.Point, 300*layout.Point)
			if len(d.Items) > 100000 {
				t.Errorf("%s %s: %d items", name, grouping, len(d.Items))
			}
		}
	}
}

// Layouts that disagree on the categories draw without failing.
func TestLayoutMixedExtended(t *testing.T) {
	data := string(extended("waterfall"))
	for _, other := range []string{"boxWhisker", "clusteredColumn"} {
		both := strings.Replace(data, "</cx:plotAreaRegion>", `<cx:series layoutId="`+other+`"/></cx:plotAreaRegion>`, 1)
		read(t, []byte(both)).Layout(400*layout.Point, 300*layout.Point)
	}
}

func TestRefresh(t *testing.T) {
	src := cells{
		"Data!$B$1":      {{"Now <new>"}},
		"Data!$B$2:$B$5": {{7.5}, {nil}, {"text"}, {errors.New("#DIV/0!")}},
	}
	for name, data := range map[string][]byte{"classic": columns(), "extended": extended("funnel")} {
		c := read(t, data)
		c.Refresh(src)
		again := read(t, c.Bytes())
		for _, c := range []*chart.Chart{c, again} {
			s := c.Groups[0].Series[0]
			if v := s.Values.Numbers; len(v) != 4 || v[0] != 7.5 || !math.IsNaN(v[1]) || v[2] != 0 || !math.IsNaN(v[3]) {
				t.Errorf("%s: values %v", name, v)
			}
			if name == "classic" && s.Name != "Now <new>" {
				t.Errorf("name %q", s.Name)
			}
			// What the source cannot resolve keeps its cache.
			if s.Categories.Len() != 4 {
				t.Errorf("%s: categories %v", name, s.Categories)
			}
		}
	}
}

func TestRefreshLevels(t *testing.T) {
	c := read(t, extended("treemap"))
	n := c.Refresh(cells{"Data!$A$2:$A$5": {{"Sweden", "Malmö"}, {"", "Lund"}}})
	d := read(t, c.Bytes()).Groups[0].Series[0].Categories
	if n != 1 || !slices.Equal(d.Strings, []string{"Malmö", "Lund"}) || !slices.Equal(d.Levels[0], []string{"Sweden", ""}) {
		t.Errorf("%d: %v %v", n, d.Strings, d.Levels)
	}
}

func TestWorkbookSource(t *testing.T) {
	w := spreadsheet.New()
	s, err := w.AddSheet("My data")
	if err != nil {
		t.Fatal(err)
	}
	s.Cell("A1").SetNumber(1)
	s.Cell("A3").SetString("three")
	s.Cell("B1").SetBool(true)
	if err := w.DefineName(spreadsheet.DefinedName{Name: "Picked", Formula: "'My data'!$A$1,'My data'!$A$3:$B$3"}); err != nil {
		t.Fatal(err)
	}
	for formula, want := range map[string]string{
		"'My data'!$A$1:$A$3":         "[[1] [<nil>] [three]]",
		"('My data'!A1,'My data'!B1)": "[[1] [true]]",
		"'My data'!A:A":               "[[1] [<nil>] [three]]",
		"Picked":                      "[[1] [three <nil>]]",
		"Gone!A1":                     "",
		"'My data'!A1:XFD1048576":     "",
		"SUM(1)":                      "",
	} {
		rows, ok := w.RangeValues(formula)
		got := ""
		if ok {
			got = fmt.Sprint(rows)
		}
		if got != want {
			t.Errorf("%s: %q, want %q", formula, got, want)
		}
	}
}

func TestFind(t *testing.T) {
	p := testPackage(t, columns(), columns())
	all, err := chart.Find(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Part.Name() != "/word/charts/chart2.xml" || all[1].Part.Name() != "/word/charts/chart10.xml" {
		t.Fatalf("found %d", len(all))
	}
	if e := all[0]; e.Name != "Frame" || e.Description != "Sales" || e.Size.CX != 5080000 {
		t.Errorf("frame %+v", e)
	}
}

// failer is what testPackage needs of a test.
type failer interface{ Fatal(...any) }

type panics struct{}

func (panics) Fatal(v ...any) { panic(fmt.Sprint(v...)) }

// testPackage holds two charts in a document, named so that their order as
// text differs from their order as numbers.
func testPackage(t failer, charts ...[]byte) *opc.Package {
	p := opc.New()
	var body strings.Builder
	body.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing" ` + namespaces +
		` xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>`)
	names := []string{"chart10.xml", "chart2.xml"}
	for i := range charts {
		body.WriteString(`<w:p><w:r><w:drawing><wp:inline><wp:extent cx="5080000" cy="3810000"/><wp:docPr id="1" name="Frame" descr="Sales"/>` +
			`<a:graphic><a:graphicData><c:chart r:id="rId` + strconv.Itoa(i+1) + `"/></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>`)
	}
	body.WriteString(`</w:body></w:document>`)
	doc, err := p.Add("/word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", []byte(body.String()))
	if err != nil {
		t.Fatal(err)
	}
	rels, err := doc.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	for i, data := range charts {
		part, err := p.Add("/word/charts/"+names[i], "application/vnd.openxmlformats-officedocument.drawingml.chart+xml", data)
		if err != nil {
			t.Fatal(err)
		}
		rels.Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/chart", part)
	}
	return p
}

func FuzzRead(f *testing.F) {
	f.Add(columns())
	for _, layout := range []string{"waterfall", "treemap", "clusteredColumn", "boxWhisker", "funnel"} {
		f.Add(extended(layout))
	}
	f.Add(classic(group("scatterChart", "", series(0, `<c:trendline><c:trendlineType val="movingAvg"/></c:trendline>`, "1", "-2"))+axes, `<c:title/>`))
	src := cells{"Data!$B$2:$B$5": {{1.0}, {-1e300}}, "Data!$A$2:$A$5": {{"a", "b"}}, "Data!$B$1": {{true}}}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		c, err := chart.Read(data)
		if err != nil {
			return
		}
		c.Layout(400*layout.Point, 300*layout.Point)
		c.Layout(3*layout.Point, 2*layout.Point)
		c.Refresh(src)
		if _, err := chart.Read(c.Bytes()); err != nil && !errors.Is(err, diag.ErrLimit) {
			t.Fatalf("refreshed part no longer reads: %v", err)
		}
	})
}
