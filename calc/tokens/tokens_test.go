package tokens_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/calc/tokens"
)

type tokenBook struct{ names []string }

func (b *tokenBook) TokenSheet(i int) (calc.SheetSpec, bool) {
	return calc.SheetSpec{First: "Data"}, i == 0
}

func (b *tokenBook) TokenName(i int) (calc.SheetSpec, string, bool) {
	if i < 1 || i > len(b.names) {
		return calc.SheetSpec{}, "", false
	}
	return calc.SheetSpec{}, strings.TrimPrefix(b.names[i-1], "_xlpm."), true
}

func (b *tokenBook) TokenExternName(int, int) (calc.SheetSpec, string, bool) {
	return calc.SheetSpec{}, "", false
}

func (b *tokenBook) TokenTable(id int) (string, []string, bool) {
	return "Stock", []string{"Item", "Qty"}, id == 1
}

func (b *tokenBook) IndexOfSheet(s calc.SheetSpec) (int, bool) { return 0, s.First == "Data" }

func (b *tokenBook) IndexOfName(_ calc.SheetSpec, name string) (int, bool) {
	if i := slices.Index(b.names, name); i >= 0 {
		return i + 1, true
	}
	if name != "Rate" && !strings.HasPrefix(name, "_xl") {
		return 0, false
	}
	b.names = append(b.names, name)
	return len(b.names), true
}

func (b *tokenBook) IndexOfExternName(calc.SheetSpec, string) (int, int, bool) { return 0, 0, false }

func (b *tokenBook) IndexOfTable(name string) (int, []string, bool) {
	return 1, []string{"Item", "Qty"}, name == "Stock"
}

var tokenFormulas = []string{
	"A1+B2*3", "-A1%", `"a"&"é𝄞"`, "SUM($A$1:B2,C3)", "SUM(A1)", "IF(A1>1,2,3)", "IF(A1,1)", "CHOOSE(2,A1,B1,C1)",
	"ROUND(A1/7,2)", "(A1:A3,C1)", "A1:C3 B2", "{1,2;\"x\",TRUE}", "Data!A1+SUM(Data!A:A)+SUM(Data!1:2)",
	"#REF!+#N/A", "NOW()", "Rate*2", "SUM(Stock[Qty])", "COUNTA(Stock)", "_xlfn.CONCAT(A1,1.5,70000)", "IFERROR(1/0,)", "LENB(A1)", "IFERROR(IFERROR(A1,B1),SUM(A1))",
}

func TestTokensRoundTrip(t *testing.T) {
	for _, format := range []tokens.Format{tokens.XLSB, tokens.BIFF8} {
		for _, use := range []tokens.Use{tokens.CellUse, tokens.SharedUse, tokens.ArrayUse} {
			for _, text := range tokenFormulas {
				if format == tokens.BIFF8 && strings.Contains(text, "Stock") {
					continue // BIFF8 has no token for structured references
				}
				book := &tokenBook{}
				cx := tokens.Context{Format: format, Use: use, Origin: calc.Cell{Row: 5, Column: 4}, Names: book, Index: book}
				f, err := calc.Parse(text)
				if err != nil {
					t.Fatalf("%s: %v", text, err)
				}
				rgce, extra, err := tokens.Encode(f.Root, cx)
				if err != nil {
					t.Errorf("format %d use %d %s: %v", format, use, text, err)
					continue
				}
				n, err := tokens.Decode(rgce, extra, cx)
				if err != nil {
					t.Errorf("format %d use %d %s: %v", format, use, text, err)
					continue
				}
				want := f.Format(calc.Stored())
				if text == "COUNTA(Stock)" {
					want = "COUNTA(Stock[])"
				}
				if got := (&calc.Formula{Root: n}).Format(calc.Stored()); got != want {
					t.Errorf("format %d use %d: %s came back as %s", format, use, want, got)
				}
			}
		}
	}
}

func TestTokensReportWhatTheyCannotSay(t *testing.T) {
	book := &tokenBook{}
	for _, text := range []string{"Gone!A1", "missing+1", "SUM(Other[Qty])"} {
		f, err := calc.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := tokens.Encode(f.Root, tokens.Context{Index: book}); !errors.Is(err, tokens.ErrTokens) {
			t.Errorf("%s: got %v", text, err)
		}
	}
}

func FuzzDecodeTokens(f *testing.F) {
	for _, text := range tokenFormulas {
		parsed, err := calc.Parse(text)
		if err != nil {
			f.Fatal(err)
		}
		book := &tokenBook{}
		if rgce, extra, err := tokens.Encode(parsed.Root, tokens.Context{Index: book}); err == nil {
			f.Add(rgce, extra, false)
		}
	}
	f.Fuzz(func(t *testing.T, rgce, extra []byte, biff8 bool) {
		cx := tokens.Context{Names: &tokenBook{names: []string{"Rate"}}}
		if biff8 {
			cx.Format = tokens.BIFF8
		}
		if n, err := tokens.Decode(rgce, extra, cx); err == nil {
			_ = (&calc.Formula{Root: n}).Format(calc.Stored())
		}
	})
}

// The high bit of the number in PtgFuncVar names a macro command ([MS-XLS]
// 2.5.198.63), not the function with the other bits.
func TestTokensOfAMacroCommandAreRefused(t *testing.T) {
	_, err := tokens.Decode([]byte{0x42, 0x00, 0x01, 0x80}, nil, tokens.Context{Format: tokens.BIFF8})
	if !errors.Is(err, tokens.ErrTokens) {
		t.Errorf("%v, want tokens.ErrTokens", err)
	}
}

func TestDecodeWithoutNames(t *testing.T) {
	for _, f := range []tokens.Format{tokens.XLSB, tokens.BIFF8} {
		node, err := tokens.Decode([]byte{0x1E, 2, 0, 0x1E, 3, 0, 0x03}, nil, tokens.Context{Format: f})
		if err != nil {
			t.Fatal(err)
		}
		if got := (&calc.Formula{Root: node}).String(); got != "2+3" {
			t.Errorf("got %q", got)
		}
	}
	// PtgName, the first defined name.
	_, err := tokens.Decode([]byte{0x23, 1, 0, 0, 0}, nil, tokens.Context{})
	if !errors.Is(err, tokens.ErrTokens) || !strings.Contains(err.Error(), "a defined name") {
		t.Errorf("a name without Names: %v", err)
	}
}
