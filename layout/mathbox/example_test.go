package mathbox_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
)

func ExampleLayout() {
	fonts := layout.NewFonts()
	// Any font with a MATH table will do; this one is made for tests.
	if err := fonts.Add(testfont.BuildMath("Cambria Math")); err != nil {
		fmt.Println(err)
		return
	}
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	eq, _ := p.AppendEquation("a/b")

	box, err := mathbox.Layout(eq, mathbox.Options{Fonts: fonts.MathFonts(), Display: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, g := range box.Glyphs {
		fmt.Printf("%s at %.0f, %.0f\n", g.Text, g.X.Points(), g.Y.Points())
	}
	fmt.Println(len(box.Rules), "rule")
	// Output:
	// 𝑎 at 0, -6
	// 𝑏 at 0, 7
	// 1 rule
}
