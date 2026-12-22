package mathbox_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onefont"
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

func mathTable(t testing.TB) []byte {
	face, err := onefont.Parse(testfont.BuildMath("Math"))
	if err != nil {
		t.Fatal(err)
	}
	return face.Table(onefont.MakeTag("MATH"))
}

func TestFontTable(t *testing.T) {
	data := mathTable(t)
	table, err := mathbox.ParseFontTable(data)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range testfont.MathConstants {
		if table.Constants[i] != int32(want) {
			t.Errorf("%v is %d, want %d", mathbox.Constant(i), table.Constants[i], want)
		}
	}
	for _, n := range []int{0, 4, 20, len(data) - 1} {
		if _, err := mathbox.ParseFontTable(data[:n]); !errors.Is(err, diag.ErrFormat) {
			t.Errorf("cut to %d bytes: %v", n, err)
		}
	}
}

// Many glyphs naming one long construction are refused, not copied out.
func TestFontTableRecordLimit(t *testing.T) {
	const glyphs, variants = 2000, 2000
	var data []byte
	word := func(v ...int) {
		for _, x := range v {
			data = append(data, byte(x>>8), byte(x))
		}
	}
	constants := mathTable(t)[10 : 10+214]
	word(1, 0, 10, 0, 10+len(constants))
	data = append(data, constants...)
	coverage := 10 + 2*glyphs
	word(100, coverage, 0, glyphs, 0)
	for range glyphs {
		word(coverage + 10)
	}
	word(2, 1, 0, glyphs-1, 0)
	word(0, variants)
	for range variants {
		word(1, 1)
	}
	if _, err := mathbox.ParseFontTable(data); !errors.Is(err, diag.ErrFormat) {
		t.Error(err)
	}
}

func FuzzFontTable(f *testing.F) {
	data := mathTable(f)
	f.Add(data)
	f.Add(data[:40])
	f.Fuzz(func(t *testing.T, data []byte) {
		if table, err := mathbox.ParseFontTable(data); err == nil {
			table.Vertical(1)
			table.ItalicsCorrection(1)
		}
	})
}
