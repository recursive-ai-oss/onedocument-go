package layout_test

import (
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/internal/textcore"
	"recursiveai.org/go/onedocument/internal/textset"
	"recursiveai.org/go/onedocument/layout"
)

func drawnIn(t testing.TB, f *layout.Fonts, family string) string {
	shaped, err := f.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "x",
		Style: &layout.Style{Font: family, Size: layout.Pt(10)}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range shaped.Substitutions() {
		if s.Requested == family {
			return s.Actual
		}
	}
	return family
}

func TestHints(t *testing.T) {
	f := layout.NewFonts()
	for _, name := range []string{"Test", "Liberation Serif", "Liberation Sans", "Liberation Mono"} {
		if err := f.Add(testfont.Build(name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		hint textcore.FontHint
		want string
	}{
		{textcore.FontHint{}, "Test"},
		{textcore.FontHint{Class: "roman"}, "Liberation Serif"},
		{textcore.FontHint{Class: "swiss"}, "Liberation Sans"},
		{textcore.FontHint{Class: "modern"}, "Liberation Mono"},
		{textcore.FontHint{Class: "swiss", Panose: "02020603050405020304"}, "Liberation Serif"},
		{textcore.FontHint{Panose: "020B0604020202020204"}, "Liberation Sans"},
		{textcore.FontHint{Panose: "02070309020205020404"}, "Liberation Mono"},
		{textcore.FontHint{Class: "auto", Panose: "zz"}, "Test"},
	} {
		c.hint.Family = "Unheard Of"
		if got := drawnIn(t, textset.WithHints(f, c.hint), "Unheard Of"); got != c.want {
			t.Errorf("%+v: %q, want %q", c.hint, got, c.want)
		}
	}
	if got := drawnIn(t, f, "Unheard Of"); got != "Test" {
		t.Errorf("the set was changed: %q", got)
	}
}

func TestProvider(t *testing.T) {
	f := layout.NewFonts()
	if err := f.Add(testfont.Build("Test")); err != nil {
		t.Fatal(err)
	}
	asked := 0
	f.SetProvider(func(family string, bold, italic bool) []byte {
		asked++
		switch family {
		case "Given", "Test":
			return testfont.Build("Provided")
		case "Broken":
			return []byte("no font")
		}
		return nil
	})
	// What the provider answers is the family asked for, also before the set.
	for _, family := range []string{"Given", "Test", "Given"} {
		if got := drawnIn(t, f, family); got != family {
			t.Errorf("%q drawn in %q", family, got)
		}
	}
	if got := drawnIn(t, f, "Broken"); got != "Test" {
		t.Errorf("data that is no font: %q", got)
	}
	if asked != 4 {
		t.Errorf("asked %d times", asked)
	}
}

func ExampleFonts_SetProvider() {
	fonts := layout.NewFonts()
	// The set still draws what the provider leaves to it.
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		fmt.Println(err)
		return
	}
	fonts.SetProvider(func(family string, bold, italic bool) []byte {
		if family == "Corporate" {
			return testfont.Build("Corporate")
		}
		return nil
	})
	shaped, err := fonts.Shape(layout.Paragraph{Spans: []layout.Span{{Text: "x",
		Style: &layout.Style{Font: "Corporate", Size: layout.Pt(10)}}}})
	found := false
	for _, s := range shaped.Substitutions() {
		found = found || s.Requested == "Corporate"
	}
	fmt.Println(found, err)
	// Output: false <nil>
}
