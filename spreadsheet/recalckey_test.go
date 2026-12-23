package spreadsheet

import (
	"testing"

	"recursiveai.org/go/onedocument/calc"
)

func r1c1(text string, at Ref) (string, bool) {
	f, err := calc.Parse(text)
	if err != nil {
		return "", false
	}
	return f.Format(calc.R1C1(calc.Cell{Row: at.Row, Column: at.Column}), calc.Stored()), true
}

// checkKeys fails if two formulas share a key but not their R1C1 form.
func checkKeys(t *testing.T, a string, atA Ref, b string, atB Ref) bool {
	keyA, okA := appendTemplateKey(nil, a, atA)
	keyB, okB := appendTemplateKey(nil, b, atB)
	if !okA || !okB || string(keyA) != string(keyB) {
		return false
	}
	formA, okA := r1c1(a, atA)
	formB, okB := r1c1(b, atB)
	if okA != okB || formA != formB {
		t.Errorf("%q in %v and %q in %v share a key but read %q (%v) and %q (%v)", a, atA, b, atB, formA, okA, formB, okB)
	}
	return true
}

func TestTemplateKey(t *testing.T) {
	shared := [][2]string{
		{"A1+B1*2", "A2+B2*2"},
		{"SUM(A1:B1)+$C$1", "SUM(A2:B2)+$C$1"},
		{`IF(C1>0,"A1",'A1 x'!D1)&Table1[A1]`, `IF(C2>0,"A1",'A1 x'!D2)&Table1[A1]`},
		{"LOG10(Sheet1!A1)+[1]Other!B1", "LOG10(Sheet1!A2)+[1]Other!B2"},
		{"IFERROR(A1#,#REF!A1)+#N/A", "IFERROR(A2#,#REF!A2)+#N/A"},
	}
	for _, p := range shared {
		if !checkKeys(t, p[0], Ref{1, 5}, p[1], Ref{2, 5}) {
			t.Errorf("%q and its copy %q have different keys", p[0], p[1])
		}
	}
	// The same text in two cells is two formulas when it has a relative part.
	for _, text := range []string{"A1", "SUM(A:A)", "SUM(1:1)", "SUM($A:B)", "A1.:.B2", "SUM(Jan1:Feb1!C3)", "LOG10 (A1)", "a1:b2", "Ü1+A1", "SUM(A : C)", "TAKE(A.:.A,2)", "x!A1", "#REF!B2", "@A1"} {
		if checkKeys(t, text, Ref{1, 5}, text, Ref{2, 7}) {
			t.Errorf("%q has one key in two cells", text)
		}
	}
}

func FuzzTemplateKey(f *testing.F) {
	for _, s := range []string{"A1+$B2", "SUM(A:A,1:1)", "Jan:Feb!A1", "LOG10(A1)", "'a'!A1&\"x\"", "T[[#This Row],[a']b]]+A1", "A1 .:B2", "1E5+.5", "#DIV/0!+A1#", "{1,2}*A1", "LET(x,A1,x)", "[1]S!A1"} {
		f.Add(s, s, uint8(1), uint8(2))
	}
	f.Fuzz(func(t *testing.T, a, b string, dr, dc uint8) {
		if len(a) > 100 || len(b) > 100 {
			return
		}
		checkKeys(t, a, Ref{3, 3}, b, Ref{3 + int(dr), 3 + int(dc)})
		checkKeys(t, a, Ref{3, 3}, a, Ref{3 + int(dr), 3 + int(dc)})
	})
}
