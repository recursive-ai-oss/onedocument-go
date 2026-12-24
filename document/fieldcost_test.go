package document

import (
	"runtime"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/internal/fieldhook"
)

// Many references must not each read every field: the work is that of the
// references and what their bookmarks cover.
func TestManyReferences(t *testing.T) {
	const n = 2000
	d := New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	var p []Paragraph
	for range n {
		marked, err := body.AddParagraph("Figure ")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := marked.AddField("SEQ Figure", "9"); err != nil {
			t.Fatal(err)
		}
		p = append(p, marked)
	}
	for i := range p {
		if _, err := p[i].AddBookmark("b" + itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		at, err := body.AddParagraph("")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := at.AddField("REF b"+itoa(i), "old"); err != nil {
			t.Fatal(err)
		}
	}
	e := newFieldEngine(d, fieldhook.Env{})
	e.load()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	refs := 0
	for _, f := range e.fields {
		if f.Type() != "REF" {
			continue
		}
		// The number is that of the sequence as computed, not as stored.
		v, _ := e.Value(f.marker(), f.Instruction())
		refs++
		if want := "Figure " + itoa(refs); strings.TrimSpace(v.Text) != want {
			t.Fatalf("reference %d: %q", refs, v.Text)
		}
	}
	runtime.ReadMemStats(&after)
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; refs != n || used > 40 {
		t.Errorf("%d references, %d MB allocated", refs, used)
	}
}
