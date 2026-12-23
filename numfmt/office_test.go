package numfmt

import (
	"strconv"
	"testing"
)

// TestExcelNumerals replays what TEXT returned for General under [DBNum1] to
// [DBNum4].
func TestExcelNumerals(t *testing.T) {
	rows := readTSV(t, "excel-numerals.tsv", 4)
	if len(rows) != 684 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, row := range rows {
		code := "[DBNum" + row[1] + "][$-" + row[0] + "]General"
		f, err := Parse(code)
		if err != nil {
			t.Fatal(err)
		}
		v, err := strconv.ParseFloat(row[2], 64)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := f.FormatNumber(v, Options{}); got != row[3] {
			t.Errorf("%s %s: got %q, want %q", code, row[2], got, row[3])
		}
	}
}

// TestExcelHijri replays TEXT under B2 for dates over the whole range.
func TestExcelHijri(t *testing.T) {
	f, err := Parse("B2yyyy/mm/dd")
	if err != nil {
		t.Fatal(err)
	}
	rows := readTSV(t, "excel-hijri.tsv", 2)
	if len(rows) != 301 {
		t.Fatalf("%d rows", len(rows))
	}
	for _, row := range rows {
		v, err := strconv.ParseFloat(row[0], 64)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := f.FormatNumber(v, Options{}); got != row[1] {
			t.Errorf("%s: got %q, want %q", row[0], got, row[1])
		}
	}
}

// TestCodesExcelRefuses holds codes Excel does not open a file with.
func TestCodesExcelRefuses(t *testing.T) {
	for _, code := range []string{"[Foo]0", "yyyy B3"} {
		if _, err := Parse(code); err == nil {
			t.Errorf("%q: no error", code)
		}
	}
}

// TestWeekdayByA holds the CJK code for the weekday.
func TestWeekdayByA(t *testing.T) {
	for code, want := range map[string]string{"[$-804]aaaa": "星期三", "[$-409]aaa": "Wed"} {
		f, err := Parse(code)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := f.FormatNumber(45000, Options{}); got != want {
			t.Errorf("%q: got %q, want %q", code, got, want)
		}
	}
}
