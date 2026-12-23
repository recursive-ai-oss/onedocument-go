package mathtable_test

import (
	"errors"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout/mathbox/mathtable"
	"recursiveai.org/go/onefont"
)

func mathTable(t testing.TB) []byte {
	face, err := onefont.Parse(testfont.BuildMath("Math"))
	if err != nil {
		t.Fatal(err)
	}
	return face.Table(onefont.MakeTag("MATH"))
}

func TestFontTable(t *testing.T) {
	data := mathTable(t)
	table, err := mathtable.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range testfont.MathConstants {
		if table.Constants[i] != int32(want) {
			t.Errorf("%v is %d, want %d", mathtable.Constant(i), table.Constants[i], want)
		}
	}
	for _, n := range []int{0, 4, 20, len(data) - 1} {
		if _, err := mathtable.Parse(data[:n]); !errors.Is(err, diag.ErrFormat) {
			t.Errorf("cut to %d bytes: %v", n, err)
		}
	}
}

// Many glyphs naming one long construction are refused, not copied out.
func TestFontTableRecordLimit(t *testing.T) {
	const glyphs, variants = 2000, 2000
	var data []byte
	word := func(v ...int) {
		for _, x := range v {
			data = append(data, byte(x>>8), byte(x))
		}
	}
	constants := mathTable(t)[10 : 10+214]
	word(1, 0, 10, 0, 10+len(constants))
	data = append(data, constants...)
	coverage := 10 + 2*glyphs
	word(100, coverage, 0, glyphs, 0)
	for range glyphs {
		word(coverage + 10)
	}
	word(2, 1, 0, glyphs-1, 0)
	word(0, variants)
	for range variants {
		word(1, 1)
	}
	if _, err := mathtable.Parse(data); !errors.Is(err, diag.ErrFormat) {
		t.Error(err)
	}
}

func FuzzFontTable(f *testing.F) {
	data := mathTable(f)
	f.Add(data)
	f.Add(data[:40])
	f.Fuzz(func(t *testing.T, data []byte) {
		if table, err := mathtable.Parse(data); err == nil {
			table.Vertical(1)
			table.ItalicsCorrection(1)
		}
	})
}

func ExampleRead() {
	face, err := onefont.Parse(testfont.BuildMath("Math"))
	if err != nil {
		fmt.Println(err)
		return
	}
	table, err := mathtable.Read(face)
	if err != nil || table == nil {
		fmt.Println("no table", err)
		return
	}
	fmt.Println(mathtable.ScriptPercentScaleDown, table.Constants[mathtable.ScriptPercentScaleDown])
	// Output: ScriptPercentScaleDown 60
}
