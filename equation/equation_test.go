package equation

import (
	"errors"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

func parseXML(t testing.TB, xml string) markup.Node {
	t.Helper()
	d, err := markup.Parse([]byte(xml))
	if err != nil {
		t.Fatalf("%v in %s", err, xml)
	}
	return d.Root()
}

func fromLinear(t testing.TB, s string) Equation {
	t.Helper()
	x, err := XML(s)
	if err != nil {
		t.Fatal(err)
	}
	return Of(parseXML(t, x))
}

// Every form here is written back as it was read.
func TestLinearRoundTrip(t *testing.T) {
	for _, s := range []string{
		"x+1=y", "a/b", "(a+b)/c", "a¦b", "a∕b", "a⁄b", "(a/b)/c", "x^2", "x_i", "x_k^n", "x^(n+1)", "x^(-1)", "(a+b)^2",
		"√(x+1)", "∛x", "∜x", "√(5&x)", "∑_(i=1)^n▒i", "∫_0^1▒x", "∏▒x", "(a+b)", "[a]", "{a∣b}", "├〖a]",
		"■(a&b@c&d)", "█(x&=1@y&=2)", "x̂", "(a+b)̂", "sin\u2061x", "¯x", "▁x", "□x", "▭x", "⏟abc", "⏞(a+b)", "x┬n",
		"x┴n", "⟡x", "⬍x", "⇳x", "(_1^2)x", `"if "x`, `a\/b`, `x\^2`, "((a))/c", "x+a/b", "a x^2", "x^2 y", "|x|",
	} {
		if got := fromLinear(t, s).Linear(); got != s {
			t.Errorf("%q is written back as %q", s, got)
		}
	}
}

func TestLinearObjects(t *testing.T) {
	for s, want := range map[string]string{
		"a/b": "f", "x^2": "sSup", "x_1^2": "sSubSup", "x^2_1": "sSubSup", "(x)": "d", "√x": "rad", "∑▒x": "nary",
		"■(a)": "m", "█(a)": "eqArr", "f\u2061x": "func", "(a": "r", "a)": "r",
	} {
		item := only(fromLinear(t, s).Arg)
		if item.Kind().String() != want {
			t.Errorf("%q: %q, want %q", s, item.Kind(), want)
		}
	}
}

func TestLinearLimits(t *testing.T) {
	for _, s := range []string{strings.Repeat("(", 1000), strings.Repeat("√", 1000), strings.Repeat("x^", 1000),
		strings.Repeat("a\u2061", 1000),
		strings.Repeat("a/", 200) + "b", strings.Repeat("(", 60) + strings.Repeat("a/", 20) + "a" + strings.Repeat(")", 60), strings.Repeat("x", maxSource+1)} {
		if _, err := XML(s); !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%.12q: %v", s, err)
		}
	}
}

const wrapped = `<m:oMath xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" ` +
	`xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:x="urn:x">` +
	`<m:f><m:fPr><x:keep/><m:ctrlPr/></m:fPr><m:num><w:ins><m:r><m:t>a</m:t></m:r></w:ins>` +
	`<w:del><m:r><m:t>z</m:t></m:r></w:del><m:r><m:t>b</m:t></m:r><m:ctrlPr/></m:num><m:den/></m:f></m:oMath>`

func TestEditKeepsTheRest(t *testing.T) {
	root := parseXML(t, wrapped)
	eq := Of(root)
	if got := eq.Linear(); got != "(ab)/()" && got != "ab/()" {
		t.Fatalf("linear %q", got)
	}
	f := only(eq.Arg)
	p := f.Properties()
	p.FractionType = "skw"
	if err := f.SetProperties(p); err != nil {
		t.Fatal(err)
	}
	if err := f.Arg("den").AppendLinear("c^2"); err != nil {
		t.Fatal(err)
	}
	if err := f.Arg("num").AppendLinear("d"); err != nil {
		t.Fatal(err)
	}
	out := string(root.XML())
	for _, want := range []string{`<x:keep/><m:type m:val="skw"/><m:ctrlPr/>`, `<w:del>`, `<m:t>d</m:t></m:r><m:ctrlPr/>`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in %s", want, out)
		}
	}
	if got := f.Properties().FractionType; got != "skw" {
		t.Errorf("type %q", got)
	}
}

func TestSettingsApply(t *testing.T) {
	root := parseXML(t, `<m:mathPr xmlns:m="`+Namespace+`" xmlns:x="urn:x"><m:brkBin m:val="after"/><x:keep/></m:mathPr>`)
	s := ParseSettings(root)
	s.SmallFractions, s.MathFont = true, `A"<B`
	if err := s.Apply(root); err != nil {
		t.Fatal(err)
	}
	if got := ParseSettings(root); got != s {
		t.Errorf("got %+v", got)
	}
	if out := string(root.XML()); !strings.Contains(out, "<x:keep/>") || strings.Index(out, "mathFont") > strings.Index(out, "brkBin") {
		t.Error(out)
	}
}

// Whatever is typed gives well-formed markup, whose linear form can be read
// again.
func FuzzLinear(f *testing.F) {
	for _, s := range []string{"(a+b)/c", "∑_(i=1)^n▒i", "■(a&b@c)", "√(3&x)", "(_1^2)x", "sin\u2061x", `"a\"b"`, "├〖a┤]", "x̂┬y"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		x, err := XML(s)
		if err != nil {
			return
		}
		if len(x) > 1<<22 {
			t.Fatalf("%d bytes from %d", len(x), len(s))
		}
		if _, err := XML(Of(parseXML(t, x)).Linear()); err != nil && !errors.Is(err, diag.ErrLimit) {
			t.Fatal(err)
		}
	})
}
