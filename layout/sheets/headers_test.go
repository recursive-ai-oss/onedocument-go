package sheets

import (
	"context"
	"testing"

	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Header and footer codes come from the file.
func FuzzHeaderCodes(f *testing.F) {
	for _, s := range []string{"&LPage &P+2 of &N&C&\"Arial,Bold Italic\"&14&A&R&KFF0000&B&I&U&E&S&X&Y&D&T&F&Z&G&&",
		"a\nb", "&", "&\"", "&K12", "&999999x", "&P-", "&P+99999999999"} {
		f.Add(s)
	}
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Test")); err != nil {
		f.Fatal(err)
	}
	b := newBuilder(context.Background(), spreadsheet.New(), config{fonts: fonts})
	f.Fuzz(func(t *testing.T, code string) {
		parts, _ := b.headerParts(code, headerFields{page: 1, pages: 2, sheet: "s"})
		total := 0
		for _, lines := range parts {
			total += len(lines)
			for _, spans := range lines {
				if _, err := b.shape(layout.Paragraph{Spans: spans}); err != nil {
					t.Fatal(err)
				}
			}
		}
		if total > 3*(maxHeader+1) {
			t.Fatalf("%d lines", total)
		}
	})
}
