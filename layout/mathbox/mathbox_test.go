package mathbox_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onedocument/markup"
)

func parse(t testing.TB, xml string) equation.Equation {
	t.Helper()
	d, err := markup.Parse([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	return equation.Of(d.Root())
}

func set(t testing.TB, linear string, o mathbox.Options, font []byte) *mathbox.Box {
	t.Helper()
	fonts := layout.NewFonts()
	if err := fonts.Add(font); err != nil {
		t.Fatal(err)
	}
	o.Fonts, o.Settings = fonts.MathFonts(), equation.DefaultSettings()
	o.Settings.MathFont = "Math"
	x, err := equation.XML(linear)
	if err != nil {
		t.Fatal(err)
	}
	box, err := mathbox.Layout(parse(t, x), o)
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// dump lists the glyphs as "text x y size" in points.
func dump(b *mathbox.Box) []string {
	var out []string
	for _, g := range b.Glyphs {
		out = append(out, fmt.Sprintf("%s %.2f %.2f %g", g.Text, g.X.Points(), g.Y.Points(), g.Size.Points()))
	}
	return out
}

// The positions follow from the constants of the test font: at 10 points one
// font unit is 0.01 point.
func TestPositions(t *testing.T) {
	font := testfont.BuildMath("Math")
	for _, c := range []struct {
		linear  string
		display bool
		want    []string
	}{
		{"x^2", false, []string{"𝑥 0.00 0.00 10", "2 5.00 -4.00 6"}},
		{"x_1^2", false, []string{"𝑥 0.00 0.00 10", "2 5.00 -4.00 6", "1 5.00 2.20 6"}},
		{"a/b", true, []string{"𝑎 0.00 -6.00 10", "𝑏 0.00 7.00 10"}},
		{"√x", false, []string{"√ 0.00 0.00 10", "𝑥 5.00 0.00 10"}},
		{"(x)", false, []string{"( 0.00 0.00 10", "𝑥 4.00 0.00 10", ") 9.00 0.00 10"}},
		{"x̂", false, []string{"𝑥 0.00 0.00 10", "̂ 1.75 0.00 10"}},
		{"-a", false, []string{"− 0.00 0.00 10", "𝑎 5.00 0.00 10"}},
	} {
		if got := dump(set(t, c.linear, mathbox.Options{Display: c.display}, font)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.linear, got, c.want)
		}
	}
}

func TestAssembledDelimiter(t *testing.T) {
	box := set(t, "(■(a@b@c@d@e))", mathbox.Options{Display: true}, testfont.BuildMath("Math"))
	parts := 0
	for _, g := range box.Glyphs {
		if g.Text == "" {
			parts++
		}
	}
	// Five rows 12 points apart need more than the taller form of 24 points.
	if parts < 5 || box.Ascent+box.Descent < 55*mathbox.Point {
		t.Errorf("%d parts, %.1f points tall", parts, (box.Ascent + box.Descent).Points())
	}
}

func TestBreaking(t *testing.T) {
	box := set(t, "a+b+c+d+e+f+g+h", mathbox.Options{Display: true, Width: 60 * mathbox.Point}, testfont.BuildMath("Math"))
	if box.Lines < 2 || box.Width > 60*mathbox.Point {
		t.Errorf("%d lines, %.1f wide", box.Lines, box.Width.Points())
	}
}

func TestNoMathTable(t *testing.T) {
	box := set(t, "(a/b)", mathbox.Options{Display: true}, testfont.Build("Math"))
	if len(box.Rules) != 1 || len(box.Glyphs) != 4 || !slices.Contains(box.Notes, "math.no-math-table") {
		t.Errorf("%d rules, %q, notes %q", len(box.Rules), dump(box), box.Notes)
	}
}

func TestLimits(t *testing.T) {
	font := testfont.BuildMath("Math")
	deep := strings.Repeat("<m:box><m:e>", 100) + "<m:r><m:t>x</m:t></m:r>" + strings.Repeat("</m:e></m:box>", 100)
	long := "<m:r><m:t>" + strings.Repeat("x+", 20_000) + "</m:t></m:r>"
	for _, content := range []string{deep, long} {
		fonts := layout.NewFonts()
		if err := fonts.Add(font); err != nil {
			t.Fatal(err)
		}
		eq := parse(t, `<m:oMath xmlns:m="`+equation.Namespace+`">`+content+`</m:oMath>`)
		box, err := mathbox.Layout(eq, mathbox.Options{Fonts: fonts.MathFonts(), Display: true, Width: 100 * mathbox.Point})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(box.Notes, "math.limit") || len(box.Glyphs) > 20_000 {
			t.Errorf("notes %q, %d glyphs", box.Notes, len(box.Glyphs))
		}
	}
}
