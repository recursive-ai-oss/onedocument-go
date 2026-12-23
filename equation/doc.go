// Package equation reads, writes and edits Office Math, the equations of Word
// documents and presentations (ECMA-376 Part 1, 22.1).
//
// Writing an equation into a paragraph and reading it back:
//
//	body, err := document.New().Body()
//	if err != nil {
//		return err
//	}
//	p, err := body.AddParagraph("")
//	if err != nil {
//		return err
//	}
//	eq, err := p.AppendEquation("x=(a+b)/2")
//	if err != nil {
//		return err
//	}
//	fmt.Println(eq.Linear())
//
// An [Equation] is a view over an m:oMath element: nothing is copied, and what
// the package does not know stays in the document as it was. Its content is a
// list of [Item] values, runs of text and objects such as fractions and
// radicals, whose arguments are lists of items again.
//
// # Linear form
//
// [Equation.Linear] writes an equation as UnicodeMath (Unicode Technical Note
// #28), and [Arg.AppendLinear] and [Arg.SetLinear] build objects from it:
// "(a+b)/c", "x_k^n", "√(x+1)", "∑_(i=1)^n▒i", "■(a&b@c&d)". Properties that
// have no linear spelling are not kept in that form.
//
// Package layout/mathbox sets equations as glyphs and rules.
package equation
