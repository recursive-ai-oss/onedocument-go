package slides_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/presentation"
)

func fonts(t testing.TB) *layout.Fonts {
	t.Helper()
	f := layout.NewFonts()
	if err := f.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	return f
}

// deck is a presentation of one blank slide.
func deck(t testing.TB) (*presentation.Presentation, *presentation.Slide) {
	t.Helper()
	p, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.AddSlide(p.Layout("Blank"))
	if err != nil {
		t.Fatal(err)
	}
	return p, s
}

func box(x, y, w, h int) presentation.Rect {
	const emu = drawing.EMU(12700)
	return presentation.Rect{X: drawing.EMU(x) * emu, Y: drawing.EMU(y) * emu, Width: drawing.EMU(w) * emu, Height: drawing.EMU(h) * emu}
}

func ExampleLayout() {
	p, _ := presentation.New()
	slide, _ := p.AddSlide(p.Layout("Blank"))
	slide.AddTextBox(presentation.Rect{X: 914400, Y: 914400, Width: 3657600, Height: 914400}, "Hello, slide")

	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	result, err := slides.Layout(p, slides.WithFonts(fonts))
	if err != nil {
		fmt.Println(err)
		return
	}
	for i, page := range result.Pages {
		for _, block := range page.Blocks {
			for _, line := range block.Lines {
				x, y := block.Place(line.X, line.Baseline)
				fmt.Printf("slide %d: %q at %.1f, %.1f\n", i+1, line.Text, x.Points(), y.Points())
			}
		}
	}
	// Output:
	// slide 1: "Hello, slide" at 79.2, 91.8
}

// lines are the level positions of the text of a page, on the page.
func lines(page *layout.Canvas) []string {
	var out []string
	for _, b := range page.Blocks {
		for _, l := range b.Lines {
			x, y := b.Place(l.X, l.Baseline)
			label := ""
			if l.Label != nil {
				label = l.Label.Text + " "
			}
			out = append(out, fmt.Sprintf("%s%s %.1f,%.1f %d", label, l.Text, x.Points(), y.Points(), b.Angle()/60000))
		}
	}
	return out
}

func TestTextBody(t *testing.T) {
	p, s := deck(t)
	add := func(b presentation.Rect, text string, set func(*drawing.BodyProperties)) *presentation.Shape {
		shape, err := s.AddTextBox(b, text)
		if err != nil {
			t.Fatal(err)
		}
		body := shape.TextBody()
		zero := drawing.Some(drawing.EMU(0))
		props := drawing.BodyProperties{InsetLeft: zero, InsetTop: zero, InsetRight: zero, InsetBottom: zero}
		if set != nil {
			set(&props)
		}
		if err := body.SetBodyProperties(props); err != nil {
			t.Fatal(err)
		}
		return shape
	}
	// 18 pt text: 9 pt a character, a line 21.6 pt tall.
	add(box(20, 20, 200, 100), "ab", func(b *drawing.BodyProperties) { b.Anchor = drawing.Some("b") })
	add(box(20, 20, 200, 100), "ab", func(b *drawing.BodyProperties) { b.Vertical = drawing.Some("vert") })
	numbered := add(box(300, 0, 200, 100), "one\ntwo", nil)
	for para := range numbered.TextBody().Paragraphs() {
		props := para.Properties()
		props.Bullet = drawing.Some(drawing.Bullet{Kind: drawing.BulletNumber, Numbers: "romanUcPeriod", StartAt: drawing.Some(4)})
		props.MarginLeft, props.Indent = drawing.Some(drawing.EMU(457200)), drawing.Some(drawing.EMU(-457200))
		if err := para.SetProperties(props); err != nil {
			t.Fatal(err)
		}
	}
	r, err := slides.Layout(p, slides.WithFonts(fonts(t)))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"ab 20.0,114.6 0",
		"ab 203.8,20.0 90",
		"IV. one 336.0,16.2 0",
		"V. two 336.0,37.8 0",
	}
	if got := lines(r.Pages[0]); !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestTableRowsGrow(t *testing.T) {
	p, s := deck(t)
	shape, err := s.AddTable(2, 2, box(0, 0, 200, 40))
	if err != nil {
		t.Fatal(err)
	}
	table, _ := shape.Table()
	table.Cell(0, 0).SetText("one\ntwo\nthree")
	table.Cell(1, 0).SetText("after")
	r, err := slides.Layout(p, slides.WithFonts(fonts(t)))
	if err != nil {
		t.Fatal(err)
	}
	// Three lines of 21.6 pt and the margins make the first row 72 pt.
	got := lines(r.Pages[0])
	if want := "after 7.2,91.8 0"; got[len(got)-1] != want {
		t.Errorf("got %q, want the last line %q", got, want)
	}
}

func TestHiddenSlidesAndLimits(t *testing.T) {
	p, s := deck(t)
	if err := s.SetHidden(true); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		options []slides.Option
		pages   int
	}{{nil, 0}, {[]slides.Option{slides.WithHiddenSlides()}, 1}} {
		r, err := slides.Layout(p, c.options...)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Pages) != c.pages {
			t.Errorf("%d pages, want %d", len(r.Pages), c.pages)
		}
	}
	if _, err := s.AddTable(21, 1000, box(0, 0, 100, 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := slides.Layout(p, slides.WithHiddenSlides(), slides.WithFonts(fonts(t))); !errors.Is(err, diag.ErrLimit) {
		t.Errorf("a table of 21000 cells: %v", err)
	}
}
