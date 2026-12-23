package sheets_test

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
	"recursiveai.org/go/onedocument/render/sheets"
	"recursiveai.org/go/onedocument/spreadsheet"
)

func book(t *testing.T) *spreadsheet.Workbook {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	w := spreadsheet.New()
	s := w.Sheet("Sheet1")
	s.Cell("A1").SetString("first")
	if err := s.SetPageSetup(spreadsheet.PageSetup{Header: "&L&D &T&R&F"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddPicture(spreadsheet.Ref{Row: 3, Column: 2}, spreadsheet.Picture{Data: data.Bytes(), Width: 127000, Height: 127000, ContentType: "image/png", Extension: "png"}); err != nil {
		t.Fatal(err)
	}
	second, err := w.AddSheet("Second")
	if err != nil {
		t.Fatal(err)
	}
	second.Cell("A1").SetString("other")
	return w
}

func paintSVG(t *testing.T, w *spreadsheet.Workbook, o render.SVGOptions, options ...render.Option) (string, *render.Result) {
	t.Helper()
	fonts := layout.NewFonts()
	if err := fonts.Add(testFont("Calibri")); err != nil {
		t.Fatal(err)
	}
	painted, err := sheets.Paint(w, append(options, render.WithFonts(fonts))...)
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for i := range painted.Pages {
		if err := painted.WriteSVG(&all, i, o); err != nil {
			t.Fatal(err)
		}
	}
	return all.String(), painted
}

func TestSheetOptions(t *testing.T) {
	w := book(t)
	plain, painted := paintSVG(t, w, render.SVGOptions{})
	if len(painted.Pages) != 2 || !strings.Contains(plain, "<image") || strings.Contains(plain, "2027") {
		t.Errorf("%d pages: %s", len(painted.Pages), plain)
	}
	at := time.Date(2027, 2, 3, 9, 5, 0, 0, time.UTC)
	dated, _ := paintSVG(t, w, render.SVGOptions{}, render.WithTime(at), render.WithFileName("report.xlsx"))
	if !strings.Contains(dated, "2/3/2027 9:05 AM") || !strings.Contains(dated, "report.xlsx") {
		t.Errorf("header: %s", dated)
	}
	one, painted := paintSVG(t, w, render.SVGOptions{}, render.WithSheets("second"))
	if len(painted.Pages) != 1 || !strings.Contains(one, "other") || strings.Contains(one, "first") {
		t.Errorf("one sheet: %s", one)
	}
	if _, err := sheets.Paint(w, render.WithSheets("none")); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a sheet there is not: %v", err)
	}
	if got, _ := paintSVG(t, w, render.SVGOptions{}, render.WithoutDrawings()); strings.Contains(got, "<image") {
		t.Error("a drawing is painted")
	}
	if got, _ := paintSVG(t, w, render.SVGOptions{}, render.WithoutDrawings(), render.WithObjectPlaceholders()); !strings.Contains(got, "#808080") {
		t.Errorf("no placeholder: %s", got)
	}

	// A painter of the caller's adds what only a picture can say in SVG.
	var seen []render.SheetObject
	got, _ := paintSVG(t, w, render.SVGOptions{}, render.WithoutDrawings(), render.WithObjectPainter(func(o render.SheetObject) {
		seen = append(seen, o)
		paint, err := o.List.AddGradient(onerender.Gradient{Kind: onerender.PaintConic, From: [2]float64{100, 100}},
			[]onerender.GradientStop{{Offset: 0, Color: onerender.Color{R: 1, A: 1}}, {Offset: 1, Color: onerender.Color{B: 1, A: 1}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := o.List.FillRect(o.NewID(), onerender.Rect{X: 90, Y: 90, W: 20, H: 20}, paint); err != nil {
			t.Fatal(err)
		}
	}))
	if len(seen) != 1 || seen[0].Sheet != "Sheet1" || seen[0].Page != 0 || seen[0].Box.Width != layout.Pt(10) {
		t.Fatalf("objects: %+v", seen)
	}
	if !strings.Contains(got, `<image x="90" y="90" width="20" height="20"`) || strings.Contains(got, "Gradient") {
		t.Errorf("the conic gradient is not a picture: %s", got)
	}
}

func TestSVGOptions(t *testing.T) {
	w := book(t)
	var pictures int
	got, _ := paintSVG(t, w, render.SVGOptions{Precision: 1, Title: `a<"b`, Language: `de"><x`,
		Images: func(*image.NRGBA) (string, bool) { pictures++; return `img/1.png?a="<`, true }}, render.WithSheets("Sheet1"))
	for _, want := range []string{"<title>a&lt;&quot;b</title>", `xml:lang="de&quot;&gt;&lt;x"`, `href="img/1.png?a=&quot;&lt;"`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if pictures != 1 {
		t.Errorf("asked for %d pictures", pictures)
	}
	full, _ := paintSVG(t, w, render.SVGOptions{}, render.WithSheets("Sheet1"))
	if len(got) >= len(full)+200 || got == full {
		t.Errorf("precision made no difference")
	}
	for _, href := range []string{"javascript:alert(1)", " JavaScript:x", "data:text/html,x", `\\host\share`} {
		got, _ := paintSVG(t, w, render.SVGOptions{Images: func(*image.NRGBA) (string, bool) { return href, true }}, render.WithSheets("Sheet1"))
		if !strings.Contains(got, `href="data:image/png;base64,`) || strings.Contains(got, "alert") || strings.Contains(got, "host") {
			t.Errorf("%q is written: %s", href, got)
		}
	}
	_, painted := paintSVG(t, w, render.SVGOptions{})
	if err := painted.WriteSVG(&strings.Builder{}, 0, render.SVGOptions{Precision: 9}); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("precision 9: %v", err)
	}
}
