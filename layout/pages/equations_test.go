package pages_test

import (
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/pages"
)

func TestEquationsInParagraphs(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.BuildMath("Cambria Math")); err != nil {
		t.Fatal(err)
	}
	d := document.New()
	body, _ := d.Body()
	p, _ := body.Paragraph(0)
	p.SetText("ab ")
	if _, err := p.AppendEquation("x/y"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AppendDisplayEquation("z=1", "right"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AppendDisplayEquation("a+b+c+d+e+f+g+h+i+j+k+l+m+n+o+p+q+r+s+t+u+v+w+x+y+z+a+b+c+d+e+f+g+h", ""); err != nil {
		t.Fatal(err)
	}
	r, err := pages.Layout(d, pages.WithFonts(fonts))
	if err != nil {
		t.Fatal(err)
	}
	page := r.Pages[0]
	if len(page.Body) != 3 {
		t.Fatalf("%d lines", len(page.Body))
	}
	inline, right, long := page.Body[0], page.Body[1], page.Body[2]
	if len(inline.Equations) != 1 || inline.Text != "ab " || inline.Height <= 12*layout.Point {
		t.Errorf("inline: %d equations, %q, %.1f tall", len(inline.Equations), inline.Text, inline.Height.Points())
	}
	edge := page.Content.X + page.Content.Width
	if e := right.Equations[0]; e.X+e.Width != edge || !e.Display {
		t.Errorf("right: ends at %.2f of %.2f", (e.X + e.Width).Points(), edge.Points())
	}
	if e := long.Equations[0]; e.Box.Lines < 2 || e.Width > page.Content.Width {
		t.Errorf("long: %d lines, %.1f wide", e.Box.Lines, e.Width.Points())
	}
	found := false
	for _, run := range inline.Runs {
		_, isMath := run.Source.(*layout.MathSource)
		found = found || isMath && len(run.Glyphs) > 0
	}
	rules := 0
	for _, f := range page.Fills {
		if f.Over {
			rules++
		}
	}
	if !found || rules != 1 {
		t.Errorf("glyph runs %v, %d rules", found, rules)
	}
}
