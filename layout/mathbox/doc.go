// Package mathbox sets an equation: it takes an equation of package equation and
// fonts and returns the glyphs, rules and strokes that draw it, using the MATH
// table of the math font (OpenType specification) and the spacing of TeX. A font
// without the table is set with fixed proportions of the em.
//
// Setting an equation:
//
//	fonts := layout.NewFonts()
//	if err := fonts.AddDir("fonts"); err != nil {
//		return err
//	}
//	box, err := mathbox.Layout(equation.Equation{}, mathbox.Options{Fonts: fonts.MathFonts()})
//	if err != nil {
//		return err
//	}
//	fmt.Println(box.Width)
//
// Only integer arithmetic is used, so an equation is set the same on every
// platform. Package layout uses this package for equations in documents.
package mathbox
