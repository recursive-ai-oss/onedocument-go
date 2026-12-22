package drawing_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
)

func ExampleGeometry_Evaluate() {
	g, _ := drawing.LookupPreset("triangle")
	out := g.Evaluate(200, 100, []drawing.Guide{{Name: "adj", Formula: "val 25000"}})
	for _, s := range out.Paths[0].Segments {
		fmt.Printf("(%v,%v)", s.Points[0].X, s.Points[0].Y)
	}
	fmt.Println()
	names, _ := drawing.AdjustNames("triangle")
	fmt.Println(names)
	// Output:
	// (0,100)(50,0)(200,100)(0,0)
	// [adj]
}

func finitePoint(p drawing.PointF) bool {
	return !math.IsNaN(p.X+p.Y) && !math.IsInf(p.X+p.Y, 0) && math.Abs(p.X) < 1e15 && math.Abs(p.Y) < 1e15
}

func TestEveryPreset(t *testing.T) {
	names := drawing.PresetNames()
	if len(names) != 186 {
		t.Fatalf("%d presets", len(names))
	}
	for _, name := range names {
		g, ok := drawing.LookupPreset(name)
		if !ok {
			t.Fatal(name)
		}
		var extreme []drawing.Guide
		for _, a := range g.Adjustments() {
			extreme = append(extreme, drawing.Guide{Name: a.Name, Formula: "val 2147483647"})
		}
		for _, size := range [][2]drawing.EMU{{914400, 914400}, {9144000, 100}, {1, 5000000}, {0, 0}} {
			for _, adjust := range [][]drawing.Guide{nil, extreme} {
				out := g.Evaluate(size[0], size[1], adjust)
				if len(out.Defects) != 0 || len(out.Paths) == 0 {
					t.Fatalf("%s at %v: %v", name, size, out.Defects)
				}
				for _, p := range out.Paths {
					for _, s := range p.Segments {
						for _, pt := range s.Points {
							if !finitePoint(pt) {
								t.Fatalf("%s at %v: %v", name, size, pt)
							}
						}
					}
				}
				for _, c := range out.Connections {
					if !finitePoint(c.At) {
						t.Fatal(name, c)
					}
				}
			}
		}
	}
}

// Each operator of ECMA-376 Part 1, 20.1.9.11, with values worked by hand. The
// shape is 400 by 200.
func TestGuideOperators(t *testing.T) {
	cases := []struct {
		formula string
		want    float64
	}{
		{"*/ w h 100", 800}, {"+- w h 50", 550}, {"+/ w h 3", 200}, {"?: 1 2 3", 2}, {"?: 0 2 3", 3}, {"?: -1 2 3", 3},
		{"abs -5", 5}, {"at2 1 1", 45 * 60000}, {"at2 -1 0", 180 * 60000}, {"at2 0 -1", -90 * 60000},
		{"cat2 10 3 4", 6}, {"cos 100 3600000", 50}, {"cos 100 cd2", -100}, {"max w h", 400}, {"min w h", 200},
		{"mod 2 3 6", 7}, {"pin 1 0 9", 1}, {"pin 1 5 9", 5}, {"pin 1 50 9", 9}, {"sat2 10 3 4", 8},
		{"sin 100 1800000", 50}, {"sin 100 3cd4", -100}, {"sqrt 81", 9}, {"tan 100 2700000", 100}, {"val ssd8", 25},
		{"val hc", 200}, {"val wd32", 12.5}, {"*/ 1 1 0", 0}, {"sqrt -1", 0},
	}
	for _, c := range cases {
		g := custom(t, `<a:gdLst><a:gd name="x" fmla="`+c.formula+`"/></a:gdLst><a:rect l="x" t="0" r="0" b="0"/>`)
		out := g.Evaluate(400, 200, nil)
		if got := out.TextRect.Left; math.Abs(got-c.want) > 1e-9 || len(out.Defects) != 0 {
			t.Errorf("%s = %v, want %v %v", c.formula, got, c.want, out.Defects)
		}
	}
}

func custom(t testing.TB, inner string) *drawing.Geometry {
	t.Helper()
	g, err := drawing.ParseCustomGeometry(parse(t, `<a:custGeom `+ns+`>`+inner+`</a:custGeom>`), diag.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestPathsAndArcs(t *testing.T) {
	// A path in its own coordinates, 10 by 10, on a shape of 100 by 200.
	g := custom(t, `<a:pathLst><a:path w="10" h="10" fill="none" stroke="0"><a:moveTo><a:pt x="10" y="5"/></a:moveTo>`+
		`<a:arcTo wR="5" hR="5" stAng="0" swAng="cd4"/><a:quadBezTo><a:pt x="0" y="10"/><a:pt x="0" y="5"/></a:quadBezTo>`+
		`<a:close/><a:arcTo wR="5" hR="5" stAng="0" swAng="-99999999"/></a:path></a:pathLst>`)
	out := g.Evaluate(100, 200, nil)
	p := out.Paths[0]
	var ops []drawing.PathOp
	for _, s := range p.Segments {
		ops = append(ops, s.Op)
	}
	want := []drawing.PathOp{drawing.MoveTo, drawing.CubicTo, drawing.QuadTo, drawing.ClosePath,
		drawing.CubicTo, drawing.CubicTo, drawing.CubicTo, drawing.CubicTo}
	if !slices.Equal(ops, want) || p.Fill != "none" || p.Stroke || !p.Extrusion {
		t.Fatal(ops, p)
	}
	near := func(a drawing.PointF, x, y float64) bool { return math.Abs(a.X-x) < 1e-6 && math.Abs(a.Y-y) < 1e-6 }
	if !near(p.Segments[1].Points[2], 50, 200) || !near(p.Segments[1].Points[0], 100, 100+100*0.5522847498307935) {
		t.Error(p.Segments[1])
	}
	// The pen returns to the start of the figure, and a sweep of more than a
	// turn is one turn.
	if !near(p.Segments[7].Points[2], 100, 100) {
		t.Error(p.Segments[7])
	}
	// An arc on a stretched ellipse ends on the ray of its angle.
	g = custom(t, `<a:pathLst><a:path><a:moveTo><a:pt x="r" y="vc"/></a:moveTo><a:arcTo wR="wd2" hR="hd2" stAng="0" swAng="2700000"/></a:path></a:pathLst>`)
	end := g.Evaluate(400, 200, nil).Paths[0].Segments
	if last := end[len(end)-1].Points[2]; math.Abs((last.X-200)-(last.Y-100)) > 1e-6 || last.X <= 200 {
		t.Error(last)
	}
}

// Guides are evaluated in order, so a loop cannot be formed: a reference to a
// later guide, or to itself, is reported and reads as 0.
func TestGuideLoops(t *testing.T) {
	g := custom(t, `<a:gdLst><a:gd name="p" fmla="+- q 1 0"/><a:gd name="q" fmla="+- p 1 0"/><a:gd name="s" fmla="val s"/>`+
		`<a:gd name="u" fmla="frob 1"/></a:gdLst><a:rect l="p" t="q" r="s" b="u"/>`)
	out := g.Evaluate(10, 10, []drawing.Guide{{Name: "nope", Formula: "val 1"}})
	if out.TextRect != (drawing.RectF{Left: 1, Top: 2}) {
		t.Error(out.TextRect)
	}
	var codes []string
	for _, d := range out.Defects {
		codes = append(codes, d.Code)
	}
	if got := strings.Join(codes, " "); got != "drawing.unknown-adjust drawing.unknown-reference drawing.unknown-reference drawing.bad-guide" {
		t.Error(got)
	}
}

func TestGeometryLimit(t *testing.T) {
	for _, inner := range []string{
		`<a:gdLst>` + strings.Repeat(`<a:gd/>`, 6) + `</a:gdLst>`,
		`<a:cxnLst>` + strings.Repeat(`<a:cxn/>`, 6) + `</a:cxnLst>`,
		`<a:pathLst>` + strings.Repeat(`<a:path/>`, 6) + `</a:pathLst>`,
		`<a:pathLst><a:path>` + strings.Repeat(`<a:close/>`, 5) + `</a:path></a:pathLst>`,
	} {
		n := parse(t, `<a:custGeom `+ns+`>`+inner+`</a:custGeom>`)
		_, err := drawing.ParseCustomGeometry(n, diag.Limits{MaxGeometryItems: 5})
		var limit *diag.LimitError
		if !errorsAs(err, &limit) || limit.Limit != "MaxGeometryItems" {
			t.Error(inner, err)
		}
	}
}

func TestShapeGeometry(t *testing.T) {
	root := parse(t, `<a:spPr `+ns+`><a:custGeom/></a:spPr>`)
	props := drawing.ShapeProperties{Node: root}
	if props.SetPresetGeometry("nope", nil) == nil || props.SetPresetGeometry("rect", []drawing.Guide{{Name: "adj", Formula: "val 1"}}) == nil {
		t.Fatal("a shape PowerPoint would refuse was written")
	}
	adjust := []drawing.Guide{{Name: "adj", Formula: "val 1000"}}
	if err := props.SetPresetGeometry("roundRect", adjust); err != nil {
		t.Fatal(err)
	}
	g, got, err := drawing.GeometryOf(props.Geometry(), diag.Limits{})
	if err != nil || !slices.Equal(got, adjust) {
		t.Fatal(err, got)
	}
	// The rounded rectangle's corner radius is 1000/100000 of the short side.
	if start := g.Evaluate(200000, 100000, got).Paths[0].Segments[0].Points[0]; start != (drawing.PointF{Y: 1000}) {
		t.Error(start)
	}
}

func FuzzGeometry(f *testing.F) {
	f.Add(`<a:avLst><a:gd name="a" fmla="val 5"/></a:avLst><a:gdLst><a:gd name="x" fmla="*/ w a 0"/></a:gdLst>`, int64(100), int64(100))
	f.Add(`<a:pathLst><a:path w="-1" h="9"><a:arcTo wR="1e9" hR="0" stAng="-5" swAng="99999999999"/><a:cubicBezTo><a:pt x="q"/></a:cubicBezTo></a:path></a:pathLst>`, int64(-5), int64(1<<62))
	f.Add(`<a:cxnLst><a:cxn ang="at2"><a:pos x="9223372036854775807"/></a:cxn></a:cxnLst><a:rect l="ssd8"/>`, int64(0), int64(0))
	f.Fuzz(func(t *testing.T, inner string, w, h int64) {
		d, err := markup.Parse([]byte(`<a:custGeom ` + ns + `>` + inner + `</a:custGeom>`))
		if err != nil {
			return
		}
		g, err := drawing.ParseCustomGeometry(d.Root(), diag.Limits{MaxGeometryItems: 1000})
		if err != nil {
			return
		}
		g.Evaluate(drawing.EMU(w), drawing.EMU(h), g.Adjustments())
	})
}
