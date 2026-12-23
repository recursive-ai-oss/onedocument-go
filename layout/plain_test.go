package layout

import (
	"math/rand/v2"
	"os"
	"reflect"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
)

// A text set directly is, to the bit, the line its paragraph gives.
func TestSingleMatchesParagraph(t *testing.T) {
	fonts := NewFonts()
	if err := fonts.Add(testfont.Build("Calibri")); err != nil {
		t.Fatal(err)
	}
	families := []string{"Calibri", "Arial", "Nowhere"}
	// A real font, where there is one, for kerning and accents.
	for _, name := range []string{"LiberationSans-Regular.ttf", "LiberationSans-Bold.ttf", "LiberationSerif-Italic.ttf"} {
		if data, err := os.ReadFile("/usr/share/fonts/truetype/liberation/" + name); err == nil {
			if err := fonts.Add(data); err != nil {
				t.Fatal(err)
			}
			families = append(families, "Liberation Sans", "Liberation Serif")
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	pick := []string{"A", "V", "T", "o", "f", "i", "1", "0", ",", ".", "-", " ", " ", "/", "(", "#", "sku-", "~"}
	texts := []string{"0", " ", "   ", " a", "a ", " a  b ", "AVATAR To.", "ffi fl", "12.50", strings.Repeat("word ", 40)}
	for range 300 {
		var b strings.Builder
		for range 1 + r.IntN(14) {
			b.WriteString(pick[r.IntN(len(pick))])
		}
		texts = append(texts, b.String())
	}
	shared := &setter{fonts, newFontCache()}
	direct := 0
	for i, text := range texts {
		for j := range 8 {
			st := &Style{Font: families[(i+j)%len(families)], Size: Pt(float64(1+r.IntN(400)) / 4), Bold: j&1 != 0, Italic: j&2 != 0}
			switch j {
			case 1:
				st.Kern, st.Underline = Point, "single"
			case 2:
				st.Superscript, st.Color = true, "FF0000"
			case 3:
				st.Subscript, st.Scale = true, 150
			case 4:
				st.LetterSpacing, st.Raise = Point/3, Point
			case 5:
				st.Complex, st.ComplexFont, st.SizeComplex = true, "Arial", Pt(9)
			case 6:
				st.LetterSpacing = -Point / 10
			}
			got, subs, ok := shared.Single(text, st)
			if !ok {
				continue
			}
			direct++
			s, err := fonts.Shape(Paragraph{Spans: []Span{{Text: text, Style: st}}, Mark: st})
			if err != nil {
				t.Fatal(err)
			}
			want := s.Line(0, unboundedLine)
			if !reflect.DeepEqual(*got, want) {
				t.Fatalf("%q %+v:\n got %+v\nwant %+v", text, *st, *got, want)
			}
			if _, widest := s.Widths(); widest != got.Right {
				t.Fatalf("%q %+v: width %d, want %d", text, *st, got.Right, widest)
			}
			if !reflect.DeepEqual(subs, s.Substitutions()) {
				t.Fatalf("%q %+v: substitutions %v, want %v", text, *st, subs, s.Substitutions())
			}
		}
	}
	if direct < len(texts)*4 {
		t.Errorf("only %d of %d texts were set directly", direct, len(texts)*8)
	}
	for _, text := range []string{"", "a\tb", "a\nb", "caf\u00e9", "\u05d0", strings.Repeat("a", maxPlain+1)} {
		if _, _, ok := shared.Single(text, &Style{Font: "Calibri"}); ok {
			t.Errorf("%.20q was set directly", text)
		}
	}
}
