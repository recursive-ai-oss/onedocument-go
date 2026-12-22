package numfmt

import "testing"

func BenchmarkAppendNumber(b *testing.B) {
	for _, c := range []struct {
		name, code string
		v          float64
	}{
		{"General", "General", 1234.5678},
		{"Thousands", "#,##0.00", 1234567.891},
		{"Date", "yyyy-mm-dd", 45000.75},
	} {
		f := MustParse(c.code)
		b.Run(c.name, func(b *testing.B) {
			buf := make([]byte, 0, 64)
			b.ReportAllocs()
			for b.Loop() {
				buf, _ = f.AppendNumber(buf[:0], c.v, Options{})
			}
		})
	}
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_, _ = Parse(`_("$"* #,##0.00_);_("$"* \(#,##0.00\);_("$"* "-"??_);_(@_)`)
	}
}
