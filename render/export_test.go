package render_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/paint"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
)

// linked paints one page with a link of each address and a figure.
func linked(t testing.TB, addresses []string, options ...render.Option) *render.Result {
	t.Helper()
	p := newPainter(t, options...)
	p.Describe(`a "title" <b>`, "en")
	p.AddPage(layout.Pt(200), layout.Pt(200))
	for i, address := range addresses {
		p.Tag(onerender.TagData{Role: onerender.TagLink, Link: address}, nil, func() {
			p.FillRect(layout.Rect{Y: layout.Pt(float64(10 * i)), Width: layout.Pt(10), Height: layout.Pt(5)}, "FF0000")
		})
	}
	p.Figure(`"><script>alert(1)</script>`, func() {
		p.FillRect(layout.Rect{Width: layout.Pt(3), Height: layout.Pt(3)}, "00FF00")
	})
	d, err := finish(p)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func written(t testing.TB, d *render.Result) (pdf, svg string) {
	t.Helper()
	var a, b bytes.Buffer
	if err := d.WritePDF(&a, render.PDFOptions{Uncompressed: true}); err != nil {
		t.Fatal(err)
	}
	if err := d.WriteSVG(&b, 0, render.SVGOptions{}); err != nil {
		t.Fatal(err)
	}
	return a.String(), b.String()
}

func TestLinks(t *testing.T) {
	kept := []string{"https://example.com/x", "mailto:a@example.com", "ftp://example.com/f"}
	local := []string{"file:///etc/passwd", `\\host\share\f.docx`, "//host/other"}
	never := []string{"javascript:alert(1)", " JavaScript:alert(2)", "data:text/html,x", "vbscript:x", "java\tscript:alert(3)"}
	all := append(append(append([]string{}, kept...), local...), never...)

	pdf, svg := written(t, linked(t, all))
	for _, want := range kept {
		if !strings.Contains(pdf, "("+want+")") || !strings.Contains(svg, `href="`+want+`"`) {
			t.Errorf("%s is not a link", want)
		}
	}
	for _, bad := range []string{"passwd", "host", "script:", "data:text"} {
		if strings.Contains(strings.ToLower(pdf), "/uri ("+bad) || strings.Contains(svg, bad+"\"") ||
			strings.Count(svg, "<a ") != len(kept) || strings.Count(pdf, "/S /URI")+strings.Count(pdf, "/S/URI") != len(kept) {
			t.Fatalf("links beyond the allowed ones are written (%s): %d in SVG", bad, strings.Count(svg, "<a "))
		}
	}

	pdf, svg = written(t, linked(t, all, render.WithLocalLinks()))
	for _, want := range []string{"file:///etc/passwd", "file://host/share/f.docx", "file://host/other"} {
		if !strings.Contains(pdf, "("+want+")") || !strings.Contains(svg, `href="`+want+`"`) {
			t.Errorf("%s is not a link with local links", want)
		}
	}
	if n := strings.Count(svg, "<a "); n != len(kept)+len(local) || strings.Contains(strings.ToLower(svg), "script:") ||
		strings.Contains(svg, "data:text") || strings.Contains(strings.ToLower(pdf), "(javascript") {
		t.Errorf("with local links, %d links", n)
	}
}

func TestSVGEscapes(t *testing.T) {
	_, svg := written(t, linked(t, []string{`https://example.com/?a="><script>&b`}))
	if strings.Contains(svg, "<script") {
		t.Error("a value broke out of its place")
	}
	d := xml.NewDecoder(strings.NewReader(svg))
	for {
		if _, err := d.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatal(err)
		}
	}
}

func TestSameBytes(t *testing.T) {
	a, b := linked(t, []string{"https://example.com"}), linked(t, []string{"https://example.com"})
	pdfA, svgA := written(t, a)
	pdfB, svgB := written(t, b)
	if pdfA != pdfB || svgA != svgB {
		t.Error("two writings differ")
	}
}

func TestSelect(t *testing.T) {
	p := newPainter(t)
	for i := 1; i <= 5; i++ {
		p.AddPage(layout.Pt(float64(i)), layout.Pt(10))
	}
	d, err := finish(p)
	if err != nil {
		t.Fatal(err)
	}
	for spec, want := range map[string]string{"": "12345", "all": "12345", "1,3": "13", "-2": "12", "4-": "45", "4-99": "45", " 2 - 3 , 5": "235",
		"0": "", "6": "", "3-2": "", "x": "", "-": "", "1,": ""} {
		got := ""
		chosen, err := d.Select(spec)
		if err == nil {
			for _, page := range chosen.Pages {
				got += fmt.Sprint(int(page.Width.Points()))
			}
		} else if !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%q: %v", spec, err)
		}
		if got != want {
			t.Errorf("%q chose %q, want %q", spec, got, want)
		}
	}
}

func TestImageOptions(t *testing.T) {
	d := linked(t, nil)
	for _, c := range []struct {
		o    render.ImageOptions
		want error
	}{
		{render.ImageOptions{DPI: 2401}, diag.ErrInvalid},
		{render.ImageOptions{Quality: 101}, diag.ErrInvalid},
		{render.ImageOptions{Width: 20000}, diag.ErrLimit},
		{render.ImageOptions{Format: format.JPEG}, nil},
		{render.ImageOptions{Format: format.WebP, Lossy: true}, nil},
		{render.ImageOptions{Format: format.TIFF, Compression: render.PackBits}, nil},
	} {
		if err := d.WriteImage(io.Discard, 0, c.o); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v", c.o, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, err := range []error{
		d.WritePDFContext(ctx, io.Discard, render.PDFOptions{}),
		d.WriteSVGContext(ctx, io.Discard, 0, render.SVGOptions{}),
		d.WriteImageContext(ctx, io.Discard, 0, render.ImageOptions{}),
		d.WriteTIFFContext(ctx, io.Discard, render.ImageOptions{}),
	} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("cancelled: %v", err)
		}
	}
}

func ExampleResult_WriteSVG() {
	c, err := paint.NewConfig(nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	p := paint.NewPainter(context.Background(), c)
	p.AddPage(layout.Pt(75), layout.Pt(75))
	p.FillRect(layout.Rect{Width: layout.Pt(30), Height: layout.Pt(15)}, "FF0000")
	d, err := finish(p)
	if err != nil {
		fmt.Println(err)
		return
	}
	var b strings.Builder
	if err := d.WriteSVG(&b, 0, render.SVGOptions{Transparent: true}); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Print(b.String())
	// Output: <svg xmlns="http://www.w3.org/2000/svg" version="1.1" width="100" height="100" viewBox="0 0 100 100"><rect x="0" y="0" width="40" height="20" fill="#FF0000"/></svg>
}
