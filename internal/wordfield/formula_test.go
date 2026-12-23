package wordfield

import (
	"strings"
	"testing"
)

type sheet struct{}

func (sheet) Bookmark(name string) (float64, bool) { return 7, name == "price" }
func (sheet) Cells(from, to string) ([]float64, bool) {
	if to != "" || from == "ABOVE" {
		return []float64{1, 2, 3}, true
	}
	return []float64{5}, from == "B2"
}

func TestFormula(t *testing.T) {
	for expr, want := range map[string]float64{
		"1+2*3": 7, "(1+2)*3": 9, "-2^2": 4, "50%": 0.5, "7>=7": 1, "2<>2": 0,
		"SUM(ABOVE)": 6, "SUM(A1:B2; 4)": 10, "average(ABOVE)": 2, "PRODUCT(2,3,4)": 24,
		"IF(price>5, ROUND(price/3, 1), 0)": 2.3, "MOD(7,3)+INT(-2.5)": -1, "B2+price": 12,
		"DEFINED(price)+DEFINED(nothing)+DEFINED(1/0)": 1, "MAX(1,MIN(5,3))": 3,
	} {
		if got, err := Formula(expr, sheet{}); err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", expr, got, err, want)
		}
	}
	for _, bad := range []string{"", "1+", "1/0", "nothing", "C9", "SUM(", "NOT()", "2 3",
		strings.Repeat("(", 100) + "1" + strings.Repeat(")", 100), strings.Repeat("1+", maxFormula) + "1"} {
		if got, err := Formula(bad, sheet{}); err == nil {
			t.Errorf("%.20s = %v, want an error", bad, got)
		}
	}
}

func TestSplice(t *testing.T) {
	for _, c := range []struct{ code, value, want string }{
		{"IF ", "a b", `IF "a b"`}, {"IF ", "", `IF ""`}, {`IF "x `, `"`, `IF "x \"`}, {" = 1 + ", "2", " = 1 + 2"},
	} {
		var b strings.Builder
		b.WriteString(c.code)
		if Splice(&b, c.value); b.String() != c.want {
			t.Errorf("%q + %q = %q, want %q", c.code, c.value, b.String(), c.want)
		}
	}
}

func FuzzFormula(f *testing.F) {
	f.Add("SUM(ABOVE)*IF(price>1,2,3)")
	f.Add("DEFINED((1+A1:B2)%^-2")
	f.Fuzz(func(t *testing.T, expr string) { Formula(expr, sheet{}) })
}
