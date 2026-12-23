// Package dmlmath finds the equations of DrawingML paragraphs, which slides and
// the shapes of sheets hold as a14:m elements among the runs.
package dmlmath

import (
	"strconv"

	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/mathbox"
	"recursiveai.org/go/onedocument/markup"
)

const (
	nsA   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsA14 = "http://schemas.microsoft.com/office/drawing/2010/main"
)

// Paragraph is where the equations of an a:p stand.
type Paragraph struct {
	// Before holds the equations that come before a run, line break or field.
	Before map[markup.Node][]equation.Found
	// After holds those after the last of them.
	After []equation.Found
	// Skip marks the runs that stand in for an equation for programs that do
	// not read them (mc:Fallback).
	Skip map[markup.Node]bool
}

// Empty reports a paragraph without equations.
func (p *Paragraph) Empty() bool { return len(p.Before) == 0 && len(p.After) == 0 }

func isRun(n markup.Node) bool {
	switch n.LocalName() {
	case "r", "br", "fld":
		return true
	}
	return false
}

// Read reads an a:p.
func Read(a markup.Node) Paragraph {
	var out Paragraph
	var pending []equation.Found
	at := func(run markup.Node) {
		if pending == nil {
			return
		}
		if out.Before == nil {
			out.Before = map[markup.Node][]equation.Found{}
		}
		out.Before[run], pending = pending, nil
	}
	for c := range a.Elements() {
		switch {
		case c.Is(nsA14, "m"):
			pending = append(pending, equation.Find(c)...)
		case c.Is(markup.CompatibilityNamespace, "AlternateContent"):
			var found []equation.Found
			for choice := range c.Elements() {
				if choice.LocalName() != "Choice" {
					continue
				}
				for m := range choice.Elements() {
					if m.Is(nsA14, "m") {
						found = append(found, equation.Find(m)...)
					}
				}
			}
			pending = append(pending, found...)
			for run := range c.Descendants() {
				switch {
				case !isRun(run) || run.NamespaceURI() != a.NamespaceURI():
				case found == nil:
					at(run)
				default:
					if out.Skip == nil {
						out.Skip = map[markup.Node]bool{}
					}
					out.Skip[run] = true
				}
			}
		case isRun(c):
			at(c)
		}
	}
	out.After = pending
	return out
}

// Setter sets the equations of one paragraph.
type Setter struct {
	Fonts *layout.Fonts
	// Base is the look of the text around the equations.
	Base *layout.Style
	// Color writes a colour as RRGGBB, "" when it cannot.
	Color func(drawing.Color) string
	// Owner is the a:p.
	Owner markup.Node
	// Note receives what was left out or approximated.
	Note func(string)
}

// look is the size, colour and font that the a:rPr of a math run states, on top
// of the text around it.
func (s *Setter) look(run markup.Node) mathbox.Format {
	out := mathbox.Format{Size: mathbox.Length(s.Base.Size), Color: s.Base.Color}
	rPr := run.Child(nsA, "rPr")
	if rPr.IsZero() {
		return out
	}
	if v, ok := rPr.Attr("", "sz"); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			out.Size = mathbox.Length(layout.Pt(float64(min(n, 400_000)) / 100))
		}
	}
	if fill := rPr.Child(nsA, "solidFill"); !fill.IsZero() && s.Color != nil {
		if c := s.Color(drawing.ParseFill(fill).Color); c != "" {
			out.Color = c
		}
	}
	out.Font, _ = rPr.Child(nsA, "latin").Attr("", "typeface")
	return out
}

// Append adds the spans of equations to those of the paragraph. An equation
// that cannot be set is noted and left out.
func (s *Setter) Append(out []layout.Span, found []equation.Found) []layout.Span {
	for _, f := range found {
		base := *s.Base
		for n := range f.Node().Descendants() {
			if n.Is(equation.Namespace, "r") {
				look := s.look(n)
				base.Size, base.Color = layout.Length(look.Size), look.Color
				break
			}
		}
		m, err := textset.SetMath(f, mathbox.Options{
			Fonts: s.Fonts.MathFonts(), Size: mathbox.Length(base.Size), Color: base.Color, Display: f.Display,
			Format: func(run equation.Item) mathbox.Format { return s.look(run.Node()) },
		}, s.Owner)
		if err != nil {
			s.Note("layout.math-skipped")
			continue
		}
		for _, note := range m.Box.Notes {
			s.Note("layout." + note)
		}
		out = append(out, textset.MathSpan(m, &base, 0))
	}
	return out
}
