package pages

import (
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onedocument/markup"
)

// math adds the spans of the equations of an m:oMath or m:oMathPara element.
func (b *builder) math(p document.Paragraph, n markup.Node, at int, out []layout.Span) []layout.Span {
	for _, found := range equation.Find(n) {
		var first markup.Node
		for d := range found.Node().Descendants() {
			if d.Is(equation.Namespace, "r") {
				first = d
				break
			}
		}
		base := b.style(p.MathRunFormat(first))
		o := mathbox.Options{
			Fonts: b.fonts.MathFonts(), Size: mathbox.Length(base.Size), Color: base.Color,
			Display: found.Display, Settings: b.mathSettings,
			Format: func(run equation.Item) mathbox.Format {
				f := p.MathRunFormat(run.Node())
				st := b.style(f)
				return mathbox.Format{Size: mathbox.Length(st.Size), Color: st.Color, Font: f.ASCII}
			},
		}
		src, err := textset.SetMath(found, o, p)
		if err != nil {
			b.note("layout.math-skipped")
			continue
		}
		for _, note := range src.Box.Notes {
			b.note("layout." + note)
		}
		out = append(out, textset.MathSpan(src, base, at))
	}
	return out
}
