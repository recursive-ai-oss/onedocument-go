package numfmt

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
)

func TestBeyondRecordedValues(t *testing.T) {
	de, _ := LocaleByName("de-DE")
	ja, _ := LocaleByName("ja-JP")
	for _, c := range []struct {
		code string
		v    float64
		o    Options
		want string
	}{
		{"#,##0.00", -1234.5, Options{Locale: de}, "-1.234,50"},
		{"General", 1234.5, Options{Locale: de}, "1234,5"},
		{"[$-409]#,##0.0", 1234.5, Options{Locale: de}, "1.234,5"},
		{"mmmm", 45000, Options{Locale: de}, "März"},
		{"[$-F800]", 45000, Options{Locale: de}, "Mittwoch, 15. März 2023"},
		{"[$-x-sysdate]dddd", 45000, Options{}, "Wednesday, March 15, 2023"},
		{"[$-de-DE]mmmm", 45000, Options{}, "März"},
		{"[$-en-US]mmmm", 45000, Options{Locale: de}, "March"},
		{"[$-ja-JP-x-gannen]ggge\"年\"", 43600, Options{}, "令和元年"},
		{"gge", 43600, Options{Locale: ja}, "令1"},
		{"yyyy-mm-dd", 0, Options{DateSystem: Date1904}, "1904-01-01"},
		{"dddd", 0, Options{DateSystem: Date1904}, "Friday"},
		{"h:mm", -0.25, Options{DateSystem: Date1904}, "-6:00"},
		{"b2yyyy/mm/dd", 45000, Options{}, "1444/08/23"},
		{"b2yyyy/mm/dd", 25404, Options{}, "1389/05/06"}, // before 1970
		{"[$-60409]d mmmm yyyy", 45000, Options{}, "23 Sha'ban 1444"},
		{"[$-3000000]0", 12, Options{}, "۱۲"},
		{"[DBNum1]0", 12, Options{Locale: ja}, "一二"},
		{"General", 123456.789, Options{GeneralWidth: 8}, "123456.8"},
		{"General", 123456.789, Options{GeneralWidth: 6}, "123457"},
		{"General", 123456789, Options{GeneralWidth: 7}, "1.2E+08"},
		{"General", -0.000001234, Options{GeneralWidth: 7}, "-1.2E-06"},
		{"General", 0.000001234, Options{GeneralWidth: 3}, "0"},
		{"General", 9.9999999999, Options{GeneralWidth: 5}, "10"},
		{"General", 9.999999e99, Options{}, "1E+100"},
		{"0.00", math.Copysign(0, -1), Options{}, "0.00"},
		{"0.0.\"\"", 0, Options{}, ""},
		{"", 1.5, Options{}, "1.5"},
		{"[>100]0", 5, Options{}, "5"},
		{"#.#0", 1, Options{}, "1.00"},
		{"[Red][<=100];0", 5, Options{}, "5"},
		{"??0.0E+0", 0, Options{}, "000.0E+0"},
		{"0,\"k\"", 1499, Options{}, "1k"},
	} {
		f, err := Parse(c.code)
		if c.code == "0.0.\"\"" {
			if err == nil {
				t.Errorf("%q parsed", c.code)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.code, err)
			continue
		}
		if got, _ := f.FormatNumber(c.v, c.o); got != c.want {
			t.Errorf("%q with %v = %q, want %q", c.code, c.v, got, c.want)
		}
	}
}

func TestStatus(t *testing.T) {
	for _, c := range []struct {
		code string
		v    float64
		o    Options
		want Status
	}{
		{"yyyy", -1, Options{}, OutOfRange},
		{"yyyy", 2958466, Options{}, OutOfRange},
		{"yyyy", 2957004, Options{DateSystem: Date1904}, OutOfRange},
		{"h:mm:ss", 2958465.999999999, Options{}, OutOfRange},
		{"0", math.NaN(), Options{}, NotRepresentable},
		{"0", math.Inf(1), Options{}, NotRepresentable},
		{"[>0]0;[<0]0", 0, Options{}, NotRepresentable},
		{"?/?", 1e11, Options{}, NotRepresentable},
		{"# ?/8", 1e300, Options{}, OK},
		{"General", 1e20, Options{GeneralWidth: 3}, NotRepresentable},
		{"[h]", 1e308, Options{}, NotRepresentable},
		{"0%", 1e308, Options{}, OK},
		{"?/?%", 1e308, Options{}, NotRepresentable},
	} {
		got, res := MustParse(c.code).FormatNumber(c.v, c.o)
		if res.Status != c.want || (c.want != OK) != (got == "########") {
			t.Errorf("%q with %v = %q, status %d, want %d", c.code, c.v, got, res.Status, c.want)
		}
	}
}

func TestHintsAndColor(t *testing.T) {
	f := MustParse(`_($* #,##0_);[Red]_($* (#,##0);@_)`)
	buf, res := f.AppendNumber([]byte("x"), 5, Options{})
	want := []Hint{{Skip, 1, '('}, {Fill, 3, ' '}, {Skip, 4, ')'}}
	if string(buf) != "x $5 " || !reflect.DeepEqual(res.Hints, want) || res.Color != 0 {
		t.Errorf("got %q %v %v", buf, res.Hints, res.Color)
	}
	if _, res = f.FormatNumber(-5, Options{}); res.Color != Red {
		t.Errorf("negative colour %v", res.Color)
	}
	if got, res := f.FormatText("a", Options{}); got != "a " || !reflect.DeepEqual(res.Hints, []Hint{{Skip, 1, ')'}}) {
		t.Errorf("text %q %v", got, res.Hints)
	}
	if c := MustParse("[color 10]0"); c.sections[0].color != 10 {
		t.Error("color 10")
	}
	if rgb, ok := Color(10).RGB(); !ok || rgb != 0x008000 || Color(10).String() != "Color10" || Red.String() != "Red" {
		t.Errorf("palette %06x %v", rgb, ok)
	}
}

func TestParseErrors(t *testing.T) {
	for code, want := range map[string]Problem{
		"0;0;0;0;0":   TooManySections,
		`0"x`:         UnterminatedString,
		"[Red":        UnterminatedBracket,
		"[Pink]0":     UnknownBracket,
		"[Color57]0":  UnknownBracket,
		"[>x]0":       InvalidCondition,
		"0;0;0;[>1]@": ConditionOnTextSection,
		`0\`:          DanglingEscape,
		"0 q":         UnexpectedCharacter,
		"0.0.0":       MultipleDecimalPoints,
		"0E+0E+0":     MultipleExponents,
		"0E+":         ExponentWithoutDigits,
		"yyyy 0":      MixedCodes,
		"0.00e+00":    MixedCodes,
		"0.00@":       MixedCodes,
		"General 0":   MixedCodes,
		"yyyy.0":      MixedCodes,
		"ss.0000":     InvalidDateCode,
		"# ?/123456":  InvalidFixedDenominator,
		"# ?/???????": InvalidFixedDenominator,
	} {
		var e *Error
		_, err := Parse(code)
		if !errors.As(err, &e) || e.Problem != want || !errors.Is(err, ErrSyntax) || !errors.Is(err, diag.ErrInvalid) || errors.Is(err, diag.ErrLimit) {
			t.Errorf("Parse(%q) = %v, want %s", code, err, want)
		}
	}
}

func TestLimits(t *testing.T) {
	if _, err := Parse(strings.Repeat("0", MaxCodeLength)); err != nil {
		t.Error(err)
	}
	if _, err := Parse(strings.Repeat("0", MaxCodeLength+1)); !errors.Is(err, ErrLimit) || !errors.Is(err, diag.ErrLimit) {
		t.Errorf("long code: %v", err)
	}
	long := strings.Repeat("a", MaxTextOutput)
	if got, res := MustParse("@").FormatText(long, Options{}); got != long || res.Status != OK {
		t.Error("single @ changed a long text")
	}
	if got, res := MustParse(strings.Repeat("@", 1000)).FormatText(long, Options{}); res.Status != TextTooLong || got != "########" {
		t.Errorf("repeated @: status %d, %d bytes", res.Status, len(got))
	}
}

func TestDateSystem(t *testing.T) {
	for _, s := range []DateSystem{Date1900, Date1904} {
		for day := 0; day <= s.MaxDay(); day += 1 + day/5000 {
			y, m, d, ok := s.Date(day)
			if back, ok2 := s.Serial(y, m, d); !ok || !ok2 || back != day {
				t.Fatalf("system %d day %d: %d-%d-%d gives %d", s, day, y, m, d, back)
			}
		}
		for day := range 70 {
			y, m, d, _ := s.Date(day)
			if back, _ := s.Serial(y, m, d); back != day {
				t.Fatalf("system %d day %d gives %d", s, day, back)
			}
		}
		if y, m, d, _ := s.Date(s.MaxDay()); y != 9999 || m != 12 || d != 31 {
			t.Errorf("last day %d-%d-%d", y, m, d)
		}
		if _, _, _, ok := s.Date(s.MaxDay() + 1); ok {
			t.Error("day past the end")
		}
	}
	for _, c := range []struct {
		s    DateSystem
		y    int
		m    time.Month
		d    int
		day  int
		good bool
	}{
		{Date1900, 1899, 12, 31, 0, false},
		{Date1900, 1900, 1, 0, 0, true},
		{Date1900, 1900, 1, 1, 1, true},
		{Date1900, 1900, 2, 28, 59, true},
		{Date1900, 1900, 2, 29, 60, true},
		{Date1900, 1900, 3, 1, 61, true},
		{Date1900, 2023, 3, 15, 45000, true},
		{Date1900, 2023, 2, 29, 0, false},
		{Date1900, 2023, 13, 1, 0, false},
		{Date1904, 1904, 1, 1, 0, true},
		{Date1904, 1903, 12, 31, 0, false},
		{Date1904, 1900, 2, 29, 0, false},
	} {
		day, ok := c.s.Serial(c.y, c.m, c.d)
		if ok != c.good || ok && day != c.day {
			t.Errorf("Serial(%d-%d-%d) = %d, %v", c.y, c.m, c.d, day, ok)
		}
	}
	if w := Date1900.Weekday(1); w != time.Sunday {
		t.Error(w)
	}
	if w := Date1900.Weekday(45000); w != time.Wednesday {
		t.Error(w)
	}
	want := time.Date(2023, 3, 15, 18, 30, 15, 250e6, time.UTC)
	serial, ok := Date1900.FromTime(want)
	if got, ok2 := Date1900.Time(serial); !ok || !ok2 || !got.Equal(want) {
		t.Errorf("round trip %v: %v", serial, got)
	}
	dt, _ := Date1900.DateTime(serial)
	if back, _ := Date1900.SerialDateTime(dt); back != serial {
		t.Errorf("SerialDateTime %v != %v", back, serial)
	}
	if dt, _ := Date1900.DateTime(59.9999999999); dt != (DateTime{Year: 1900, Month: 2, Day: 29}) {
		t.Errorf("carry into the next day: %+v", dt)
	}
	for _, serial := range []float64{0.5, 60, -1, math.NaN(), 1e300} {
		if _, ok := Date1900.Time(serial); ok {
			t.Errorf("Time(%v) succeeded", serial)
		}
	}
}

func TestBuiltIn(t *testing.T) {
	for _, l := range locales {
		for id := range MaxBuiltInID + 1 {
			if code, ok := BuiltInCode(id, l); ok {
				if _, err := Parse(code); err != nil {
					t.Errorf("%s %d: %v", l.Name, id, err)
				}
			}
		}
		for _, code := range []string{l.ShortDate, l.LongDate, l.LongTime} {
			if MustParse(code).sections[0].kind != kindDate {
				t.Errorf("%s: %q is not a date code", l.Name, code)
			}
		}
	}
	for id, want := range map[int]string{
		5: `"$"#,##0_);\("$"#,##0\)`, 8: `"$"#,##0.00_);[Red]\("$"#,##0.00\)`, 14: "m/d/yyyy",
		22: "m/d/yyyy h:mm", 41: `_(* #,##0_);_(* \(#,##0\);_(* "-"_);_(@_)`,
		44: `_("$"* #,##0.00_);_("$"* \(#,##0.00\);_("$"* "-"??_);_(@_)`,
	} {
		if got, _ := BuiltInCode(id, nil); got != want {
			t.Errorf("BuiltInCode(%d) = %q, want %q", id, got, want)
		}
		if got, ok := BuiltInID(want, nil); !ok || got != id {
			t.Errorf("BuiltInID(%q) = %d", want, got)
		}
	}
	if _, ok := BuiltInCode(27, nil); ok {
		t.Error("27 in US English")
	}
	if got, _ := MustParse("[$-D000000]0").FormatNumber(5, Options{}); got != "๕" {
		t.Error(got)
	}
}

func TestCategory(t *testing.T) {
	for code, want := range map[string]struct {
		c    Category
		cell string
	}{
		"General": {CategoryGeneral, "G"}, "0": {CategoryNumber, "F0"}, "#,##0.00": {CategoryNumber, ",2"},
		`"$"#,##0_);[Red]\("$"#,##0\)`: {CategoryCurrency, "C0-"}, "0%": {CategoryPercentage, "P0"},
		"0.00E+00": {CategoryScientific, "S2"}, "# ?/?": {CategoryFraction, "G"}, "m/d/yy": {CategoryDate, "D4"},
		"d-mmm-yy": {CategoryDate, "D1"}, "d-mmm": {CategoryDate, "D2"}, "mmm-yy": {CategoryDate, "D3"},
		"mm/dd": {CategoryDate, "D5"}, "h:mm:ss AM/PM": {CategoryTime, "D6"}, "h:mm AM/PM": {CategoryTime, "D7"},
		"h:mm:ss": {CategoryTime, "D8"}, "h:mm": {CategoryTime, "D9"}, "m/d/yy h:mm": {CategoryDateTime, "D4"},
		"@": {CategoryText, "G"}, `_("$"* #,##0.00_)`: {CategoryAccounting, "C2"}, `"x"`: {CategoryCustom, "G"},
	} {
		f := MustParse(code)
		if f.Category() != want.c || f.CellCode() != want.cell {
			t.Errorf("%q: %v %q, want %v %q", code, f.Category(), f.CellCode(), want.c, want.cell)
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	f := MustParse(`[$-F800]`)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, l := range locales {
				f.FormatNumber(45000, Options{Locale: l})
			}
		}()
	}
	wg.Wait()
}

func TestNoAllocations(t *testing.T) {
	buf := make([]byte, 0, 128)
	hints := make([]Hint, 0, 8)
	for _, code := range []string{
		"General", "0", "0.00", "#,##0.00", "0%", "0.00E+00", "# ??/??", "m/d/yyyy",
		"yyyy-mm-dd hh:mm:ss.000", "[h]:mm", "[$-F800]", "[$-411]ggge",
		`_("$"* #,##0.00_);_("$"* \(#,##0.00\);_("$"* "-"??_);_(@_)`,
	} {
		f := MustParse(code)
		o := Options{Hints: hints}
		f.AppendNumber(buf, 1, o) // fill the system format cache
		if n := testing.AllocsPerRun(100, func() { f.AppendNumber(buf, 45000.123, o) }); n != 0 {
			t.Errorf("%q: %v allocations", code, n)
		}
	}
}

func TestParseText(t *testing.T) {
	for _, c := range []struct {
		code string
		v    float64
		want string
	}{
		{"abc", 0, "a43c"},
		{"1,234.5", 0, "1234.5"},
		{"1,234.5", 1, "12341.5"},
	} {
		f, err := ParseText(c.code)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := f.FormatNumber(c.v, Options{}); got != c.want {
			t.Errorf("%v under %q = %q, want %q", c.v, c.code, got, c.want)
		}
	}
	if _, err := Parse("abc"); err == nil {
		t.Error("Parse accepts abc")
	}
}

// What desktop Excel shows.
func TestAsExcelAnswers(t *testing.T) {
	for _, c := range []struct {
		code string
		v    float64
		want string
	}{
		{"1.5", 3, "13.5"},
		{"[DBNum2][$-804]yy", 45000, "贰拾叁"},
	} {
		f, err := Parse(c.code)
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := f.FormatNumber(c.v, Options{}); got != c.want {
			t.Errorf("%s of %v = %q, want %q", c.code, c.v, got, c.want)
		}
	}
}

// Excel accepts a run of month, day, hour or second letters longer than the
// longest code and reads it as that code.
func TestLongDateRuns(t *testing.T) {
	for code, want := range map[string]string{
		"mmmmmm": "March", "ddddd": "Wednesday", "hhh": "12", "sss": "00", "yyyyy": "2023",
	} {
		f, err := Parse(code)
		if err != nil {
			t.Errorf("Parse(%q): %v", code, err)
			continue
		}
		if got, _ := f.FormatNumber(45000.5243, Options{}); got != want {
			t.Errorf("%q = %q, want %q", code, got, want)
		}
	}
}

func TestLongDenominators(t *testing.T) {
	for code, want := range map[string]string{
		"# ??????/??????": "45000   5243/10000 ",
		"# ?/0":           "45000 1/2",
		"# ?/12345":       "45000 6472/12345",
	} {
		if got, _ := MustParse(code).FormatNumber(45000.5243, Options{}); got != want {
			t.Errorf("%q = %q, want %q", code, got, want)
		}
	}
}
