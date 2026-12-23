package numfmt

import (
	"math"
	"strings"
	"testing"
)

func seedCodes(f *testing.F, add func(code string)) {
	seen := map[string]bool{}
	for _, row := range readTSV(f, "excel-grid.tsv", 6) {
		if !seen[row[1]] {
			seen[row[1]] = true
			add(row[1])
		}
	}
}

func FuzzParse(f *testing.F) {
	seedCodes(f, func(code string) { f.Add(code) })
	// One input at and past each limit.
	f.Add(strings.Repeat("0", MaxCodeLength))
	f.Add(strings.Repeat("0", MaxCodeLength+1))
	f.Add("0;0;0;@;0")                           // a fifth section
	f.Add("# ?/99999")                           // the largest fixed denominator
	f.Add("# ?/100000")                          // one digit more
	f.Add("# ???????/???????")                   // too many denominator placeholders
	f.Add("[" + strings.Repeat("h", 1000) + "]") // a very wide elapsed count
	f.Add(strings.Repeat("mmmm", 200) + "yyyy")
	f.Fuzz(func(t *testing.T, code string) {
		nf, err := Parse(code)
		if err != nil {
			return
		}
		nf.Category()
		nf.CellCode()
		for _, v := range []float64{0, 1, -1, 0.5, 60, 45000.75, -1234567.891, 1e300, 5e-324} {
			for _, o := range []Options{{}, {DateSystem: Date1904, GeneralWidth: 1}} {
				nf.FormatNumber(v, o)
			}
		}
		nf.FormatText("text", Options{})
	})
}

func FuzzFormat(f *testing.F) {
	seedCodes(f, func(code string) { f.Add(code, 1234.5678, "text", 0, false) })
	f.Add("General", math.MaxFloat64, "", 1, true)
	// The output limit of repeated @, and the longest number outputs.
	f.Add(strings.Repeat("@", MaxCodeLength), 0.0, strings.Repeat("a", MaxTextOutput/MaxCodeLength+1), 0, false)
	f.Add("@", 0.0, strings.Repeat("a", MaxTextOutput+1), 0, false)
	f.Add("["+strings.Repeat("s", 1000)+"]", math.MaxFloat64/1e6, "", 0, false)
	f.Add(strings.Repeat("0", MaxCodeLength), 1e308, "", 0, false)
	f.Fuzz(func(t *testing.T, code string, v float64, text string, width int, mac bool) {
		nf, err := Parse(code)
		if err != nil {
			return
		}
		o := Options{GeneralWidth: width % 400}
		if mac {
			o.DateSystem = Date1904
		}
		check := func(out []byte, res Result, want string) {
			if string(out) != "<"+want {
				t.Fatalf("append %q, format %q", out, want)
			}
			for _, h := range res.Hints {
				if h.Pos < 1 || h.Pos > len(out) {
					t.Fatalf("hint at %d of %d", h.Pos, len(out))
				}
			}
		}
		s, res := nf.FormatNumber(v, o)
		if len(s) > 1<<18 {
			t.Fatalf("%d bytes from a %d byte code", len(s), len(code))
		}
		out, res2 := nf.AppendNumber([]byte("<"), v, o)
		if res.Status != res2.Status {
			t.Fatal("status differs")
		}
		check(out, res2, s)
		s, _ = nf.FormatText(text, o)
		if len(s) > MaxTextOutput+len(text)+8 {
			t.Fatalf("%d bytes of text", len(s))
		}
		out, res = nf.AppendText([]byte("<"), text, o)
		check(out, res, s)
	})
}
