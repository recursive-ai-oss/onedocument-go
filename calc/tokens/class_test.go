package tokens_test

import (
	"encoding/hex"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
)

type addInBook struct{ tokenBook }

func (b *addInBook) IndexOfExternName(s calc.SheetSpec, _ string) (int, int, bool) {
	return 0, 1, s.IsZero()
}

// The expected bytes are those desktop Excel 16.0 saves. In BIFF8, 24 01 00 00 c0
// is A2 and 25 01 00 03 00 00 c0 00 c0 is A2:A4, both with the reference class;
// 44 and 45 are their value class, 64 and 65 their array class.
func TestTokenClasses(t *testing.T) {
	const (
		one   = "0100 00c0"
		three = "0100 0300 00c0 00c0"
	)
	for _, c := range []struct {
		text  string
		array bool
		want  string
	}{
		// A parameter that takes references, of one that wants a value.
		{"SUM(A2,A2)", false, "24" + one + "24" + one + "4202 0400"},
		{"SUM(A2)", false, "24" + one + "1910 0000"},
		{"ABS(A2:A4)", false, "45" + three + "41 1800"},
		// In an array formula values stay values, but what stands in SUM
		// is an array.
		{"ABS(A2:A4)", true, "45" + three + "41 1800"},
		{"SUM(ABS(A2:A4))", true, "65" + three + "61 1800 1910 0000"},
		// Array parameters make arrays in any formula.
		{"SUMPRODUCT(ABS(A2:A4))", false, "65" + three + "61 1800 4201 e400"},
		// The condition of IF follows the formula, not what surrounds it.
		{"SUMPRODUCT(IF(A2:A4,1))", false, "45" + three + "1902 0700 1e0100 1908 0300 6202 0100 4201 e400"},
		// An array constant is an array inside a function.
		{"SUM({1})", false, "60 00000000000000 1910 0000"},
		// An add-in function is a name of the add-in book.
		{"EDATE(A2,A2)", false, "39 0000 01000000 24" + one + "24" + one + "4203 ff00"},
		// A function newer than the format is called by its stored name.
		{"IFERROR(A2,A2)", false, "23 01000000 44" + one + "24" + one + "4203 ff00"},
	} {
		book := &addInBook{}
		cx := tokens.Context{Format: tokens.BIFF8, Origin: calc.Cell{Row: 1, Column: 4}, Index: book}
		if c.array {
			cx.Use = tokens.ArrayUse
		}
		f, err := calc.Parse(c.text)
		if err != nil {
			t.Fatal(err)
		}
		rgce, _, err := tokens.Encode(f.Root, cx)
		if err != nil {
			t.Errorf("%s: %v", c.text, err)
			continue
		}
		if got, want := hex.EncodeToString(rgce), strings.ReplaceAll(c.want, " ", ""); got != want {
			t.Errorf("%s (array %t):\n got %s\nwant %s", c.text, c.array, got, want)
		}
	}
}
