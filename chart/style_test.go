package chart_test

import (
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/chart"
	"recursiveai.org/go/onedocument/layout"
)

// dated is a chart of one series against dates.
func dated(kind, settings, axis string, days, values []string) []byte {
	ser := `<c:ser><c:idx val="0"/><c:order val="0"/>` + red +
		`<c:cat><c:numLit><c:formatCode>m/d/yyyy</c:formatCode>` + points(days) + `</c:numLit></c:cat><c:val><c:numLit>` +
		points(values) + `</c:numLit></c:val></c:ser>`
	ax := `<c:dateAx><c:axId val="1"/><c:scaling/><c:axPos val="b"/><c:crossAx val="2"/>` + axis + `</c:dateAx>` +
		`<c:valAx><c:axId val="2"/><c:scaling><c:max val="100"/><c:min val="0"/></c:scaling><c:axPos val="l"/><c:crossAx val="1"/></c:valAx>`
	return classic(group(kind, settings, ser)+ax, "")
}

func boxes(d *chart.Drawing) []float64 {
	var out []float64
	for _, b := range filled(d, 0xff, 0, 0) {
		out = append(out, b.X, b.Width)
	}
	return out
}

func TestDateAxis(t *testing.T) {
	// 45658 is 1 January 2025 in the 1900 date system.
	for _, tc := range []struct {
		name, axis    string
		days          []string
		want          []float64 // left edge and width of each column
		labels, never []string
	}{
		// Five days: a place of 64 points each, in date order.
		{"days", "", []string{"45662", "45658", "45659"},
			[]float64{40 + 19.2, 25.6, 40 + 64 + 19.2, 25.6, 40 + 4*64 + 19.2, 25.6},
			[]string{"1/1/2025", "1/3/2025", "1/5/2025"}, nil},
		// The first of January, February and April: four months.
		{"months", "", []string{"45658", "45689", "45748"},
			[]float64{40 + 24, 32, 40 + 80 + 24, 32, 40 + 240 + 24, 32},
			[]string{"3/1/2025", "4/1/2025"}, []string{"1/2/2025"}},
		{"base unit given", `<c:baseTimeUnit val="years"/>`, []string{"45658", "46023"},
			[]float64{40 + 48, 64, 40 + 160 + 48, 64}, []string{"1/1/2026"}, []string{"2/1/2025"}},
		{"major unit", `<c:majorUnit val="2"/><c:majorTimeUnit val="months"/>`, []string{"45658", "45689", "45748"},
			[]float64{40 + 24, 32, 40 + 80 + 24, 32, 40 + 240 + 24, 32},
			[]string{"1/1/2025", "3/1/2025"}, []string{"2/1/2025", "4/1/2025"}},
	} {
		d := read(t, dated("barChart", "", tc.axis, tc.days, []string{"50", "50", "50"}[:len(tc.days)])).Layout(400*layout.Point, 300*layout.Point)
		got := boxes(d)
		if len(got) != len(tc.want) {
			t.Errorf("%s: columns %v", tc.name, got)
			continue
		}
		for i := range got {
			if math.Abs(got[i]-tc.want[i]) > 0.02 {
				t.Errorf("%s: columns %v, want %v", tc.name, got, tc.want)
				break
			}
		}
		for _, s := range tc.labels {
			if !slices.Contains(texts(d), s) {
				t.Errorf("%s: no label %q in %v", tc.name, s, texts(d))
			}
		}
		for _, s := range tc.never {
			if slices.Contains(texts(d), s) {
				t.Errorf("%s: label %q in %v", tc.name, s, texts(d))
			}
		}
	}
}

func TestDateAxisLine(t *testing.T) {
	c := read(t, dated("lineChart", "", "", []string{"45658", "45659", "45662"}, []string{"10", "20", "30"}))
	c.Blanks = chart.BlanksGap
	var lines []int
	for _, it := range c.Layout(400*layout.Point, 300*layout.Point).Items {
		if it.Stroke != nil && it.Stroke.Color == (color.NRGBA{0x4f, 0x81, 0xbd, 0xff}) || it.Stroke != nil && it.Stroke.Width == 2.25 {
			lines = append(lines, len(it.Path))
		}
	}
	// The dates without a value do not break the line.
	if !slices.Equal(lines, []int{3}) {
		t.Errorf("lines of %v points", lines)
	}
}

func TestDateAxisBounded(t *testing.T) {
	d := read(t, dated("barChart", "", `<c:baseTimeUnit val="days"/>`, []string{"1", "2958465", "1e300"}, []string{"1", "2", "3"})).Layout(400*layout.Point, 300*layout.Point)
	if len(d.Items) > 5000 || !slices.ContainsFunc(d.Notes, func(s string) bool { return strings.Contains(s, "made larger") }) {
		t.Errorf("%d items, notes %v", len(d.Items), d.Notes)
	}
	// Categories that are not numbers are not dates.
	data := strings.ReplaceAll(string(columns()), "catAx", "dateAx")
	if got := texts(read(t, []byte(data)).Layout(400*layout.Point, 300*layout.Point)); !slices.Contains(got, "North") {
		t.Errorf("texts %v", got)
	}
}

func TestDataTable(t *testing.T) {
	data := string(columns())
	data = strings.Replace(data, "</c:plotArea>", `<c:dTable><c:showHorzBorder val="1"/><c:showKeys val="1"/></c:dTable></c:plotArea>`, 1)
	c := read(t, []byte(data))
	if c.Table == nil || !c.Table.HorizontalBorder || !c.Table.Keys || c.Table.Outline || c.Table.VerticalBorder {
		t.Fatalf("table %+v", c.Table)
	}
	d := c.Layout(400*layout.Point, 300*layout.Point)
	got := texts(d)
	for _, s := range []string{"20", "80", "Series 0"} {
		if !slices.Contains(got, s) {
			t.Errorf("no text %q in %v", s, got)
		}
	}
	// The table takes the place of the category labels.
	if n := len(slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s != "North" })); n != 1 {
		t.Errorf("North %d times", n)
	}
	for _, it := range d.Items {
		if it.Text != nil && (it.Text.Text == "North" || it.Text.Text == "80") && it.Text.Y < d.PlotArea.Y+d.PlotArea.Height && it.Text.Text == "North" {
			t.Errorf("%q inside the plot", it.Text.Text)
		}
	}
	// The value of the second category stands under the second column.
	columns := filled(d, 0xff, 0, 0)
	for _, it := range d.Items {
		if it.Text != nil && it.Text.Text == "80" && it.Text.Y > d.PlotArea.Y+d.PlotArea.Height {
			mid := it.Text.X + it.Text.Width/2
			if math.Abs(mid-(columns[1].X+columns[1].Width/2)) > 0.02 {
				t.Errorf("value at %v, column %v", mid, columns[1])
			}
		}
	}
}

// styled is a bar chart of n series with a c:style, or none for 0.
func styled(style, n int) []byte {
	var sers string
	for i := range n {
		sers += series(i, "", "20", "80", "40", "100")
	}
	s := string(classic(group("barChart", "", sers)+axes, ""))
	if style == 0 {
		return []byte(s)
	}
	return []byte(strings.Replace(s, "<c:chart>", `<c:style val="`+strconv.Itoa(style)+`"/><c:chart>`, 1))
}

// colours are the fills of the columns, one of each, in paint order.
func colours(d *chart.Drawing) []color.NRGBA {
	var out []color.NRGBA
	for _, it := range d.Items {
		if it.Fill != nil && math.Abs(it.Path.Bounds().X+it.Path.Bounds().Width-d.Width) > 1 && it.Path.Bounds().Width < 100 && !slices.Contains(out, it.Fill.Color) {
			out = append(out, it.Fill.Color)
		}
	}
	return out
}

func lightness(c color.NRGBA) int { return int(c.R) + int(c.G) + int(c.B) }

func TestBuiltInStyles(t *testing.T) {
	// The accents of the Office theme.
	accent1, accent2, accent3 := color.NRGBA{0x44, 0x72, 0xc4, 0xff}, color.NRGBA{0xed, 0x7d, 0x31, 0xff}, color.NRGBA{0xa5, 0xa5, 0xa5, 0xff}
	lay := func(style, n int) *chart.Drawing {
		return read(t, styled(style, n)).Layout(400*layout.Point, 300*layout.Point)
	}
	if got := colours(lay(2, 3)); !slices.Equal(got, []color.NRGBA{accent1, accent2, accent3}) {
		t.Errorf("style 2: %v", got)
	}
	// Styles 1 and 3 to 8 go from dark to light: grays, and one accent.
	if got := colours(lay(3, 3)); len(got) != 3 || got[1] != accent1 || lightness(got[0]) >= lightness(got[1]) || lightness(got[1]) >= lightness(got[2]) {
		t.Errorf("style 3: %v", got)
	}
	if got := colours(lay(4, 1)); !slices.Equal(got, []color.NRGBA{accent2}) {
		t.Errorf("style 4: %v", got)
	}
	for _, c := range colours(lay(1, 3)) {
		if c.R != c.G || c.G != c.B {
			t.Errorf("style 1: %v is not gray", c)
		}
	}
	background := func(d *chart.Drawing) color.NRGBA { return d.Items[0].Fill.Color }
	white, black := color.NRGBA{255, 255, 255, 255}, color.NRGBA{0, 0, 0, 255}
	if a, b := background(lay(2, 1)), background(lay(42, 1)); a != white || b != black {
		t.Errorf("chart areas %v and %v", a, b)
	}
	// Styles 9 to 16 rule the columns off with light lines.
	lines := 0
	for _, it := range lay(10, 2).Items {
		if it.Fill != nil && it.Fill.Color == accent2 && it.Stroke != nil && it.Stroke.Color == white {
			lines++
		}
	}
	if lines != 4 {
		t.Errorf("style 10: %d outlined columns", lines)
	}
	for k := 1; k <= 48; k++ {
		finite(t, "style "+strconv.Itoa(k), lay(k, 8))
	}
}

const styleNS = `xmlns:cs="http://schemas.microsoft.com/office/drawing/2012/chartStyle" ` +
	`xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`

const colorPart = `<cs:colorStyle ` + styleNS + ` meth="cycle"><a:srgbClr val="102030"/><a:srgbClr val="405060"/>` +
	`<cs:variation/><cs:variation><a:lumMod val="50000"/></cs:variation></cs:colorStyle>`

const stylePart = `<cs:chartStyle ` + styleNS + `>` +
	`<cs:chartArea><cs:lnRef idx="0"/><cs:fillRef idx="1"><a:srgbClr val="EEEEEE"/></cs:fillRef><cs:effectRef idx="0"/><cs:fontRef idx="minor"/></cs:chartArea>` +
	`<cs:dataPoint><cs:lnRef idx="0"/><cs:fillRef idx="1"><cs:styleClr val="auto"/></cs:fillRef><cs:effectRef idx="0"/><cs:fontRef idx="minor"/></cs:dataPoint>` +
	`<cs:gridlineMajor><cs:lnRef idx="0"/><cs:fillRef idx="0"/><cs:effectRef idx="0"/><cs:fontRef idx="minor"/>` +
	`<cs:spPr><a:ln w="25400"><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></a:ln></cs:spPr></cs:gridlineMajor>` +
	`<cs:valueAxis><cs:lnRef idx="0"/><cs:fillRef idx="0"/><cs:effectRef idx="0"/><cs:fontRef idx="minor"><a:srgbClr val="0000FF"/></cs:fontRef>` +
	`<cs:defRPr sz="700"/></cs:valueAxis></cs:chartStyle>`

func TestStyleParts(t *testing.T) {
	data := strings.Replace(string(styled(5, 5)), `<c:axPos val="l"/>`, `<c:axPos val="l"/><c:majorGridlines/>`, 1)
	c := read(t, []byte(data))
	if err := c.SetStyleParts([]byte(stylePart), []byte(colorPart)); err != nil {
		t.Fatal(err)
	}
	d := c.Layout(400*layout.Point, 300*layout.Point)
	if got := d.Items[0].Fill.Color; got != (color.NRGBA{0xee, 0xee, 0xee, 0xff}) {
		t.Errorf("chart area %v", got)
	}
	// Two colours, then both darker, then round again.
	want := []color.NRGBA{{0x10, 0x20, 0x30, 0xff}, {0x40, 0x50, 0x60, 0xff}, {0x08, 0x10, 0x18, 0xff}, {0x20, 0x28, 0x30, 0xff}}
	if got := colours(d); !slices.Equal(got, want) {
		t.Errorf("columns %v", got)
	}
	grid := slices.ContainsFunc(d.Items, func(it chart.Item) bool {
		return it.Stroke != nil && it.Stroke.Color == (color.NRGBA{0, 255, 0, 255}) && it.Stroke.Width == 2
	})
	label := slices.ContainsFunc(d.Items, func(it chart.Item) bool {
		return it.Text != nil && it.Text.Text == "100" && it.Text.Size == 7 && it.Text.Color == (color.NRGBA{0, 0, 255, 255})
	})
	if !grid || !label {
		t.Errorf("gridline %v, label %v", grid, label)
	}
	for _, bad := range []string{"<a/>", "<cs:chartStyle"} {
		if err := c.SetStyleParts([]byte(bad), nil); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestFindStyleParts(t *testing.T) {
	p := testPackage(t, styled(2, 2))
	found, err := chart.Find(p)
	if err != nil {
		t.Fatal(err)
	}
	part := found[0].Part
	colors, err := p.Add("/word/charts/colors1.xml", "application/vnd.ms-office.chartcolorstyle+xml", []byte(colorPart))
	if err != nil {
		t.Fatal(err)
	}
	rels, err := part.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rels.Add("http://schemas.microsoft.com/office/2011/relationships/chartColorStyle", colors)
	found, err = chart.Find(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := colours(found[0].Chart.Layout(400*layout.Point, 300*layout.Point)); len(got) != 2 || got[0] != (color.NRGBA{0x10, 0x20, 0x30, 0xff}) {
		t.Errorf("columns %v", got)
	}
}

func TestPatternFill(t *testing.T) {
	const patt = `<c:spPr><a:pattFill prst="dkHorz"><a:fgClr><a:srgbClr val="FF0000"/></a:fgClr><a:bgClr><a:srgbClr val="0000FF"/></a:bgClr></a:pattFill></c:spPr>`
	d := read(t, []byte(strings.Replace(string(columns()), red, patt, 1))).Layout(400*layout.Point, 300*layout.Point)
	n := 0
	for _, it := range d.Items {
		if p := it.Fill; p != nil && p.Pattern != nil {
			n++
			want := chart.Pattern{Preset: "dkHorz", Foreground: color.NRGBA{255, 0, 0, 255}, Background: color.NRGBA{0, 0, 255, 255}}
			if *p.Pattern != want || p.Color != want.Foreground {
				t.Errorf("pattern %+v", p.Pattern)
			}
		}
	}
	// Three columns and the legend key.
	if n != 4 {
		t.Errorf("%d patterned fills", n)
	}
}

func TestSurfaceBands(t *testing.T) {
	data := classic(group("surfaceChart", "", series(0, "", "0", "10", "20", "30")+series(1, "", "10", "20", "30", "40"))+axes, `<c:legend/>`)
	got := texts(read(t, data).Layout(400*layout.Point, 300*layout.Point))
	// The legend names the bands of the scale of 0 to 100, not the series.
	if !slices.Contains(got, "0-20") || !slices.Contains(got, "80-100") {
		t.Errorf("texts %v", got)
	}
}

func TestBubbleSizeIsWidth(t *testing.T) {
	const ser = `<c:ser><c:xVal><c:numLit>` + `<c:ptCount val="2"/><c:pt idx="0"><c:v>1</c:v></c:pt><c:pt idx="1"><c:v>3</c:v></c:pt>` +
		`</c:numLit></c:xVal><c:yVal><c:numLit><c:ptCount val="2"/><c:pt idx="0"><c:v>20</c:v></c:pt><c:pt idx="1"><c:v>60</c:v></c:pt></c:numLit></c:yVal>` +
		`<c:bubbleSize><c:numLit><c:ptCount val="2"/><c:pt idx="0"><c:v>1</c:v></c:pt><c:pt idx="1"><c:v>4</c:v></c:pt></c:numLit></c:bubbleSize></c:ser>`
	ax := strings.ReplaceAll(axes, "catAx", "valAx")
	for _, tc := range []struct {
		setting string
		ratio   float64
	}{{"", 2}, {`<c:sizeRepresents val="area"/>`, 2}, {`<c:sizeRepresents val="w"/>`, 4}} {
		var widths []float64
		for _, it := range read(t, classic(`<c:bubbleChart>`+ser+tc.setting+`<c:axId val="1"/><c:axId val="2"/></c:bubbleChart>`+ax, "")).Layout(400*layout.Point, 300*layout.Point).Items {
			if it.Fill != nil && slices.ContainsFunc(it.Path, func(s chart.Segment) bool { return s.Kind == chart.CubicTo }) {
				widths = append(widths, it.Path.Bounds().Width)
			}
		}
		if len(widths) != 2 || math.Abs(widths[1]/widths[0]-tc.ratio) > 0.01 {
			t.Errorf("%s: widths %v", tc.setting, widths)
		}
	}
}

func FuzzStyleParts(f *testing.F) {
	f.Add([]byte(stylePart), []byte(colorPart))
	f.Add([]byte(strings.Replace(stylePart, `val="auto"`, `val="65535"`, 1)), []byte(strings.Replace(colorPart, "cycle", "withinLinearReversed", 1)))
	f.Fuzz(func(t *testing.T, style, colors []byte) {
		c := read(t, styled(2, 8))
		if c.SetStyleParts(style, colors) == nil {
			c.Layout(400*layout.Point, 300*layout.Point)
		}
	})
}

func TestRadarPointMarker(t *testing.T) {
	const point = `<c:marker><c:symbol val="square"/></c:marker><c:dPt><c:idx val="1"/><c:marker><c:symbol val="square"/>` +
		`<c:spPr><a:solidFill><a:srgbClr val="00FF00"/></a:solidFill></c:spPr></c:marker></c:dPt>`
	d := read(t, classic(group("radarChart", "", series(0, point, "20", "80", "40", "100"))+axes, "")).Layout(400*layout.Point, 300*layout.Point)
	if got := filled(d, 0, 0xff, 0); len(got) != 1 {
		t.Errorf("markers in the point's colour: %v", got)
	}
}
