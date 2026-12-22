package wordfield

import (
	"testing"
	"time"
)

func TestNumberPicture(t *testing.T) {
	for _, c := range []struct {
		v             float64
		picture, want string
	}{
		{15, "$###", "$ 15"}, {222492, "x##", "492"}, {2.675, "0.00", "2.68"}, {-2, "$0;-$0.00;z", "-$2.00"},
		{0, "0;0;'nil'", "nil"}, {-10, "-##", "-10"}, {80, "-##", " 80"}, {-0.001, "0.0", "0.0"},
		{1234567, "#,##0", "1,234,567"}, {7, "00,000", "00,007"}, {99.995, "0.00", "100.00"},
	} {
		if got := NumberPicture(c.v, c.picture); got != c.want {
			t.Errorf("%v %q: %q, want %q", c.v, c.picture, got, c.want)
		}
	}
}

func TestCompare(t *testing.T) {
	for _, c := range []struct {
		a, op, b string
		want     bool
	}{{"10", ">", "9", true}, {"10a", ">", "9", false}, {"Abc", "=", "a?C", true}, {"a", "<>", "*", false}, {"1,000", "=", "1000", true}} {
		if got, ok := Compare(c.a, c.op, c.b); got != c.want || !ok {
			t.Error(c, got, ok)
		}
	}
}

func FuzzFormat(f *testing.F) {
	f.Add("1234.5", "$#,##0.00;(0);'z'", "d MMM yyyy h:mm am/pm", "Roman")
	f.Add("-1e15", "x.x#-+", "'\\", "DollarText")
	f.Add("2024-03-09", "", "\\", "OrdText")
	f.Fuzz(func(t *testing.T, v, numeric, date, general string) {
		Format(Text(v), Switches{Numeric: numeric, Date: date, General: []string{general}})
		if n, ok := ParseNumber(v); ok {
			Format(Number(n), Switches{Numeric: numeric, General: []string{general}})
		}
		DatePicture(time.Unix(0, 0).UTC(), date)
		Compare(v, "=", numeric)
	})
}
