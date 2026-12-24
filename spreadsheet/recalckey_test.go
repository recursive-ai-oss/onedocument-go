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

// The key's reader of cell references takes what the parser takes: a word it
// passed over as a name would keep a relative reference in the key.
func TestTemplateKeyReadsReferences(t *testing.T) {
	for _, word := range []string{
		"A100", "A00000100", "A000000100", "$A$00000100", "A$00000001", "$A00001048576", "a0000001", "XFD1048576", "XFE1",
		"AAAA1", "A1048577", "A0", "A00000000", "A99999999", "A100000000", "$$A1", "A1$", "A", "1", "$1", "A1B",
	} {
		var want *calc.RefNode
		if f, err := calc.Parse(word); err == nil {
			want, _ = f.Root.(*calc.RefNode)
		}
		got, ok := keyCell(word)
		if ok != (want != nil) || ok && got != want.From {
			t.Errorf("%q: the key reads %+v (%v), the parser %+v", word, got, ok, want)
		}
	}
}

// Copies of one formula text are different formulas when it is relative, also
// when its row is written with leading zeros.
func TestRecalculateReferenceWithLeadingZeros(t *testing.T) {
	w := New()
	sheet := w.Sheet("Sheet1")
	sheet.Cell("A100").SetNumber(1)
	sheet.Cell("A116").SetNumber(2)
	for _, cell := range []string{"C3", "C19"} {
		if err := sheet.Cell(cell).SetFormula("A00000100"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Recalculate(); err != nil {
		t.Fatal(err)
	}
	for _, cell := range []string{"C3", "C19"} {
		if v, ok := sheet.Cell(cell).Number(); !ok || v != 1 {
			t.Errorf("%s = %v (%v), want the value of A100, 1", cell, v, ok)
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
