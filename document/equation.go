package document

import (
	"recursiveai.org/go/onedocument/equation"
	"recursiveai.org/go/onedocument/markup"
)

// Equations returns the equations of the body in document order, those in
// tables and text boxes included. See package equation to read and edit them.
func (d *Document) Equations() []equation.Found {
	body, err := d.Body()
	if err != nil || body == nil {
		return nil
	}
	return equation.Find(body.Node())
}

// Equations returns the equations of the paragraph in order.
func (p Paragraph) Equations() []equation.Found { return equation.Find(p.node) }

// AppendEquation adds an inline equation, given in linear form such as
// "x=(-b±√(b^2-4ac))/2a", to the end of the paragraph.
func (p Paragraph) AppendEquation(linear string) (equation.Equation, error) {
	n, err := appendMath(p.node, "oMath")
	if err != nil {
		return equation.Equation{}, err
	}
	eq := equation.Of(n)
	if err := eq.AppendLinear(linear); err != nil {
		_ = n.Remove()
		return equation.Equation{}, err
	}
	return eq, nil
}

// AppendDisplayEquation adds an equation that stands on a line of its own to the
// end of the paragraph. Justification is "left", "right", "center",
// "centerGroup" or "" to follow the document.
func (p Paragraph) AppendDisplayEquation(linear, justification string) (equation.Equation, error) {
	switch justification {
	case "", "left", "right", "center", "centerGroup":
	default:
		return equation.Equation{}, invalid("docx.math-justification", "there is no justification "+justification)
	}
	para, err := appendMath(p.node, "oMathPara")
	if err != nil {
		return equation.Equation{}, err
	}
	fail := func(err error) (equation.Equation, error) {
		_ = para.Remove()
		return equation.Equation{}, err
	}
	if justification != "" {
		m := para.Prefix()
		if _, err := para.AppendXML("<" + m + ":oMathParaPr><" + m + ":jc " + m + `:val="` + justification +
			`"/></` + m + ":oMathParaPr>"); err != nil {
			return fail(err)
		}
	}
	n, err := appendMath(para, "oMath")
	if err != nil {
		return fail(err)
	}
	eq := equation.Of(n)
	if err := eq.AppendLinear(linear); err != nil {
		return fail(err)
	}
	return eq, nil
}

// appendMath adds an empty math element to parent, declaring the namespace
// where it is not in scope.
func appendMath(parent markup.Node, local string) (markup.Node, error) {
	prefix, ok := parent.LookupPrefix(nsM)
	if !ok {
		prefix, ok = parent.LookupPrefix("http://purl.oclc.org/ooxml/officeDocument/math")
	}
	decl := ""
	if !ok || prefix == "" {
		prefix, decl = "m", ` xmlns:m="`+nsM+`"`
	}
	return parent.AppendXML("<" + prefix + ":" + local + decl + "/>")
}

// MathRunFormat returns the resolved formatting of a math run (m:r) of the
// paragraph. For the zero Node it is that of a run without direct formatting.
func (p Paragraph) MathRunFormat(run markup.Node) RunFormat {
	if run.IsZero() {
		var none RunProperties
		return *p.runFormat(&none)
	}
	return Run{p, run}.Format()
}

// MathSettings returns the math settings of the document.
func (d *Document) MathSettings() equation.Settings {
	return equation.ParseSettings(d.settingsRoot().Child(nsM, "mathPr"))
}

// SetMathSettings changes the math settings, creating the settings part if
// needed. What is as it was is not rewritten.
func (d *Document) SetMathSettings(s equation.Settings) error {
	root, err := d.ensurePart("settings", "")
	if err != nil {
		return err
	}
	mathPr := root.Child(nsM, "mathPr")
	if mathPr.IsZero() {
		if equation.ParseSettings(mathPr) == s {
			return nil
		}
		if mathPr, err = insertOrdered(root, settingsOrder, "mathPr", `<m:mathPr xmlns:m="`+nsM+`"/>`); err != nil {
			return err
		}
	}
	return s.Apply(mathPr)
}
