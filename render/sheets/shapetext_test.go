package sheets_test

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// shape is an anchor of a shape over the cells from the second column and third
// row to the fifth column and seventh row.
func shape(xfrm, body, paragraphs string) string {
	at := func(name string, col, row int) string {
		return fmt.Sprintf("<%s><col>%d</col><colOff>0</colOff><row>%d</row><rowOff>0</rowOff></%[1]s>", name, col, row)
	}
	return "<twoCellAnchor>" + at("from", 1, 2) + at("to", 4, 6) + `<sp><nvSpPr><cNvPr id="2" name="s"/><cNvSpPr/></nvSpPr><spPr>` +
		xfrm + `<a:prstGeom prst="rect"/></spPr><txBody><a:bodyPr ` + body + `/><a:lstStyle/>` + paragraphs + `</txBody></sp><clientData/></twoCellAnchor>`
}

// shapeBook is a workbook whose sheet has a drawing holding the anchors.
func shapeBook(t *testing.T, anchors string) *spreadsheet.Workbook {
	t.Helper()
	const xdr = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
	w := spreadsheet.New()
	s := w.Sheet("Sheet1")
	s.Cell("A1").SetNumber(5)
	part, err := w.Package().Add("/xl/drawings/drawing1.xml", "application/vnd.openxmlformats-officedocument.drawing+xml",
		[]byte(`<wsDr xmlns="`+xdr+`" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">`+anchors+`</wsDr>`))
	if err != nil {
		t.Fatal(err)
	}
	rels, err := s.Part().Relationships()
	if err != nil {
		t.Fatal(err)
	}
	rel := rels.Add("http://schemas.openxmlformats.org/officeDocument/2006/relationships/drawing", part)
	if _, err := s.Node().AppendXML(`<drawing xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" r:id="` + rel.ID + `"/>`); err != nil {
		t.Fatal(err)
	}
	return w
}

// run is one paragraph of one run.
func run(pPr, rPr, text string) string {
	return `<a:p><a:pPr ` + pPr + `/><a:r><a:rPr ` + rPr + `/><a:t>` + text + `</a:t></a:r></a:p>`
}

// glyphs are the positions, in pixels, of the glyphs of the text that begins
// with m.
func glyphs(t *testing.T, svg string) []float64 {
	t.Helper()
	found := regexp.MustCompile(` x="([0-9. -]+)" y="[0-9.-]+">m`).FindStringSubmatch(svg)
	if found == nil {
		t.Fatalf("no text: %s", svg)
	}
	var out []float64
	for _, f := range strings.Fields(found[1]) {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// Text that is not wrapped is aligned to its shape, however long it is, and
// shows past it.
func TestShapeTextUnwrapped(t *testing.T) {
	// The advance of every glyph of the test font and an inset, in pixels.
	const advance, inset = 22.0 / 3, 9.6
	// The width of the three columns the shape covers.
	const box = 336.366 - 134.491
	for _, n := range []int{4, 60} {
		at := map[string][]float64{}
		for _, align := range []string{"l", "ctr", "r"} {
			w := shapeBook(t, shape("", `wrap="none"`, run(`algn="`+align+`"`, "", strings.Repeat("m", n))))
			svg, painted := paintSVG(t, w, render.SVGOptions{})
			at[align] = glyphs(t, svg)
			if cut := slices.Contains(painted.Notes, "layout.shape-text-cut"); cut != (n == 60 && align != "l") {
				t.Errorf("%d characters %s: notes %v", n, align, painted.Notes)
			}
		}
		wide := float64(n) * advance
		left := at["l"][0] - inset
		right := at["r"][0] + wide + inset
		if middle := at["ctr"][0] + wide/2; math.Abs(right-left-box) > 0.1 || math.Abs(middle-(left+right)/2) > 0.1 {
			t.Errorf("%d characters: box from %v to %v, centred text about %v", n, left, right, middle)
		}
	}
}

// The text of a shape turns with it and has the formatting of its runs.
func TestShapeTextFormatting(t *testing.T) {
	plain := run("", "", "mm")
	for _, c := range []struct{ name, xfrm, body, paragraphs, want string }{
		{"turned", `<a:xfrm rot="5400000"/>`, "", plain, `matrix\(0 1 -1 0 [^)]*\)"><text`},
		{"upside down", `<a:xfrm flipV="1"/>`, "", plain, `matrix\(-1 0 0 -1 `},
		{"vertical", "", `vert="vert270"`, plain, `matrix\(0 -1 1 0 `},
		{"underline", "", "", run("", `u="sng"`, "mm"), `height="0.733"`},
		{"strikethrough", "", "", run("", `strike="sngStrike"`, "mm"), `height="0.733"`},
		{"capitals", "", "", run("", `cap="all"`, "mm"), ">MM<"},
		{"list style", "", "", `<a:p><a:pPr><a:buChar char="o"/></a:pPr><a:r><a:t>mm</a:t></a:r></a:p>`, ">o<"},
		{"cut", "", `vertOverflow="clip"`, plain, `<g clip-path="url\(#i4\)"><text`},
	} {
		svg, _ := paintSVG(t, shapeBook(t, shape(c.xfrm, c.body, c.paragraphs)), render.SVGOptions{})
		if !regexp.MustCompile(c.want).MatchString(svg) {
			t.Errorf("%s: no %s in %s", c.name, c.want, svg)
		}
	}
}

// The text of a sheet printed smaller is smaller with it.
func TestShapeTextScaled(t *testing.T) {
	w := shapeBook(t, shape("", "", run("", "", "mm")))
	if err := w.Sheet("Sheet1").SetPageSetup(spreadsheet.PageSetup{ScalePercent: 50}); err != nil {
		t.Fatal(err)
	}
	if svg, _ := paintSVG(t, w, render.SVGOptions{}); !strings.Contains(svg, "matrix(0.5 0 0 0.5 ") {
		t.Errorf("not scaled: %s", svg)
	}
}
