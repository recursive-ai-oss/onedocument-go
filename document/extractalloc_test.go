package document_test

import (
	"testing"

	"recursiveai.org/go/onedocument/document"
)

// Extracting text allocates a little for each paragraph and nothing for the
// names, runs and text boxes it looks at on the way.
func TestExtractTextAllocations(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	const paragraphs = 200
	for range paragraphs {
		if _, err := body.AddParagraph("The quick brown fox."); err != nil {
			t.Fatal(err)
		}
	}
	if n := testing.AllocsPerRun(5, func() {
		if _, err := d.ExtractText(); err != nil {
			t.Fatal(err)
		}
	}); n > 8*paragraphs {
		t.Errorf("%v allocations for %d paragraphs", n, paragraphs)
	}
}
