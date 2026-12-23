package numfmt_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/numfmt"
)

func ExampleFormat_Sections() {
	for _, s := range numfmt.MustParse(`[>=100]"big";[<0][Blue]0;0.0%`).Sections() {
		fmt.Println(s.Condition, s.Bound, s.Color != 0, s.Percent)
	}
	// Output:
	// >= 100 false false
	// < 0 true false
	//  0 false true
}

func TestMaxWidth(t *testing.T) {
	for _, c := range []struct {
		code  string
		v     float64
		width int
		want  string
	}{
		{"0.00", 1234.5, 7, "1234.50"},
		{"0.00", 1234.5, 6, "######"},
		{"General", 1234567.5, 7, "1234568"},
		{"General", -1234567.5, 7, "-1E+06"},
		{"General", -1234567.5, 2, "##"},
		{"0", 5, 0, "5"},
	} {
		got, res := numfmt.MustParse(c.code).FormatNumber(c.v, numfmt.Options{MaxWidth: c.width})
		if got != c.want || (res.Status == numfmt.TooWide) != (got[0] == '#') {
			t.Errorf("%s of %v in %d = %q (%d), want %q", c.code, c.v, c.width, got, res.Status, c.want)
		}
	}
}

func TestConditionOnTextOffset(t *testing.T) {
	_, err := numfmt.Parse("0;0;0;[>1]@")
	var e *numfmt.Error
	if !errors.As(err, &e) || e.Offset != 6 {
		t.Errorf("error %v, want offset 6", err)
	}
}
