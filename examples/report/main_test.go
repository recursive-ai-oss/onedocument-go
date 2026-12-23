package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onepdf"
	"recursiveai.org/go/onepdf/text"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/render"
)

var update = flag.Bool("update", false, "write the picture of the first page anew")

const picture = "../../docs/img/report.png"

func TestReport(t *testing.T) {
	out := filepath.Join(t.TempDir(), "report")
	if err := run("invoice.docx", "order.xlsx", out); errors.Is(err, diag.ErrUnsupported) {
		t.Skip("no fonts on this machine to lay out pages with:", err)
	} else if err != nil {
		t.Fatal(err)
	}

	doc, err := document.OpenFile(out + ".docx")
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	var body strings.Builder
	if err := doc.WriteText(&body); err != nil {
		t.Fatal(err)
	}
	// 204.00 + 174.00 + 115.20 + 117.50 + 160.00 = 770.70, and a fifth more.
	for _, want := range []string{"Invoice Q-2026-0147", "Sugar paper, assorted, A3", "770.70", "154.14", "924.84"} {
		if !strings.Contains(body.String(), want) {
			t.Errorf("the Word file does not say %q", want)
		}
	}
	if strings.Contains(body.String(), "{") {
		t.Error("a tag is left in the Word file")
	}
	chart, err := doc.Package().Part("/word/charts/chart1.xml").Data()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Sheet1!$A$2:$A$6", "<c:v>Glue sticks, pack of 30</c:v>", "<c:v>117.5</c:v>"} {
		if !bytes.Contains(chart, []byte(want)) {
			t.Errorf("the chart does not hold %s", want)
		}
	}

	pdf, err := onepdf.OpenFile(out + ".pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer pdf.Close()
	if n := pdf.PageCount(); n != 1 {
		t.Errorf("the PDF has %d pages, not 1", n)
	}
	said, err := text.Plain(pdf)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Quillmoss Paper Works", "Marrowby Primary School", "924.84", "Where the money goes"} {
		if !strings.Contains(said, want) {
			t.Errorf("the PDF does not say %q", want)
		}
	}

	checkPicture(t, out+".docx")
}

// checkPicture compares the picture in the documentation with the first page
// as it is painted now, in a thin grey frame.
func checkPicture(t *testing.T, docx string) {
	file, err := onedocument.Open(docx)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	pages, err := file.Paint(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range pages.Substitutions {
		if strings.HasPrefix(s.Requested, "Liberation") {
			t.Skipf("the picture needs Liberation Sans and Serif: %v", pages.Substitutions)
		}
		t.Errorf("a font the example does not name is asked for: %v", s)
	}
	const width, frame = 1600, 2
	var page bytes.Buffer
	if err := pages.WriteImage(&page, 0, render.ImageOptions{Width: width - 2*frame}); err != nil {
		t.Fatal(err)
	}
	painted, err := png.Decode(&page)
	if err != nil {
		t.Fatal(err)
	}
	want := image.NewRGBA(image.Rect(0, 0, width, painted.Bounds().Dy()+2*frame))
	draw.Draw(want, want.Bounds(), image.NewUniform(color.RGBA{0xC4, 0xC8, 0xC6, 0xFF}), image.Point{}, draw.Src)
	draw.Draw(want, want.Bounds().Inset(frame), painted, painted.Bounds().Min, draw.Src)

	if *update {
		var file bytes.Buffer
		encoder := png.Encoder{CompressionLevel: png.BestCompression}
		if err := encoder.Encode(&file, want); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(picture, file.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(picture)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= 300_000 {
		t.Errorf("the picture takes %d bytes", len(data))
	}
	have, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if have.Bounds() != want.Bounds() {
		t.Fatalf("the picture is %v, the page %v; run go test -update", have.Bounds(), want.Bounds())
	}
	// Pixels that differ by more than smoothing does.
	changed := 0
	for y := range want.Bounds().Dy() {
		for x := range width {
			a := color.GrayModel.Convert(have.At(x, y)).(color.Gray).Y
			b := color.GrayModel.Convert(want.At(x, y)).(color.Gray).Y
			if max(a, b)-min(a, b) > 48 {
				changed++
			}
		}
	}
	// A changed digit of the table is some hundred pixels.
	if changed > 100 {
		t.Errorf("the picture is out of date: %d pixels differ; run go test -update", changed)
	}
}
