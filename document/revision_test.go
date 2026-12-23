package document_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
)

const by = `w:author="Ann" w:date="2020-01-02T03:04:05Z"`

const tracked = `<w:p><w:r><w:t xml:space="preserve">Keep </w:t></w:r><w:ins w:id="1" ` + by + `><w:r><w:t xml:space="preserve">new </w:t></w:r></w:ins>` +
	`<w:del w:id="2" ` + by + `><w:r><w:delText xml:space="preserve">old </w:delText></w:r></w:del><w:r><w:t>end</w:t></w:r></w:p>` +
	`<w:p><w:pPr><w:rPr><w:del w:id="3" ` + by + `/></w:rPr></w:pPr><w:moveFromRangeStart w:id="4" w:name="m"/><w:moveFrom w:id="5" ` + by + `><w:r><w:t>x</w:t></w:r></w:moveFrom><w:moveFromRangeEnd w:id="4"/></w:p><w:p/>`

// example returns the body of a new document holding one paragraph of text.
func example(text string) (*document.Document, document.Paragraph) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		panic(err)
	}
	p, _ := body.Paragraph(0)
	if err := p.SetText(text); err != nil {
		panic(err)
	}
	return d, p
}

func ExampleDocument_Track() {
	d, p := example("Hello old world")
	track, err := d.Track("Ann", document.TrackDate(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)))
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := track.ReplaceText(p, 6, 3, "new"); err != nil {
		fmt.Println(err)
	}
	fmt.Println(p.TextIn(document.Original))
	fmt.Println(p.TextIn(document.Accepted))
	for _, s := range p.Segments() {
		fmt.Printf("%q [%s]\n", s.Text, s.Change)
	}
	// Output:
	// Hello old world
	// Hello new world
	// "Hello " []
	// "old" [delete]
	// "new" [insert]
	// " world" []
}

func ExampleDocument_Revisions() {
	d, p := example("one two")
	track, err := d.Track("Ann")
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := track.DeleteText(p, 3, 4); err != nil {
		fmt.Println(err)
	}
	if err := track.InsertText(p, 0, "and "); err != nil {
		fmt.Println(err)
	}
	revisions, err := d.Revisions()
	if err != nil {
		fmt.Println(err)
	}
	for _, r := range revisions {
		p, _ := r.Paragraph()
		fmt.Printf("%s %q by %s, %s in %q\n", r.Kind, r.Text(), r.Author, r.Kind.Scope(), p.Text())
	}
	// Keep the deletion out and the insertion in.
	if err := d.Accept(revisions[0]); err != nil {
		fmt.Println(err)
	}
	if err := d.Reject(revisions[1]); err != nil {
		fmt.Println(err)
	}
	fmt.Println(p.Text())
	// Output:
	// insert "and " by Ann, content in "and one"
	// delete " two" by Ann, content in "and one"
	// and one two
}

func ExampleDocument_AcceptAll() {
	d, p := example("draft")
	track, err := d.Track("Ann")
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := track.InsertParagraph(p, "final"); err != nil {
		fmt.Println(err)
	}
	if err := track.DeleteParagraph(p); err != nil {
		fmt.Println(err)
	}
	if err := d.AcceptAll(); err != nil {
		fmt.Println(err)
	}
	body, err := d.Body()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%q\n", body.Text())
	// Output: "final"
}

func ExampleStory_ParagraphsIn() {
	d, p := example("one")
	track, err := d.Track("Ann")
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := track.InsertParagraph(p, "two"); err != nil {
		fmt.Println(err)
	}
	body, err := d.Body()
	if err != nil {
		fmt.Println(err)
		return
	}
	for p := range body.ParagraphsIn(document.Original) {
		fmt.Printf("%q %v\n", p.TextIn(document.Original), p.JoinsNextIn(document.Original))
	}
	// Output:
	// "one" false
	// "" true
}

func TestRevisions(t *testing.T) {
	data := parts(t, map[string]string{"body": tracked})
	d := open(t, data)
	revisions, err := d.Revisions()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range revisions {
		got = append(got, fmt.Sprintf("%s:%d:%s", r.Kind, r.ID, r.MoveName()))
	}
	if want := "[insert:1: delete:2: markDelete:3: moveFrom:5:m]"; fmt.Sprint(got) != want {
		t.Errorf("revisions %v, want %s", got, want)
	}
	if err := d.Reject(revisions...); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	body, _ := d.Body()
	if got, want := body.Text(), "Keep old end\nx\n"; got != want {
		t.Errorf("rejected text %q, want %q", got, want)
	}
	for p := range body.Paragraphs() {
		if x := string(p.Node().XML()); strings.Contains(x, "Range") || strings.Contains(x, "delText") {
			t.Errorf("left behind: %s", x)
		}
	}
	// Resolved revisions are passed over.
	if err := d.Accept(revisions...); err != nil {
		t.Error(err)
	}
	if err := open(t, data).Accept(revisions...); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a revision of another document: %v", err)
	}
}

// A table put beside an empty paragraph leaves that paragraph untracked.
func TestTrackedTable(t *testing.T) {
	d := open(t, parts(t, map[string]string{"body": `<w:p><w:r><w:t>a</w:t></w:r></w:p><w:p/>`}))
	track, err := d.Track("Ann")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := track.InsertTable(paragraphs(t, d)[0], [][]string{{"x"}}); err != nil {
		t.Fatal(err)
	}
	if err := d.RejectAll(); err != nil {
		t.Fatal(err)
	}
	if n := len(paragraphs(t, d)); n != 2 {
		t.Errorf("%d paragraphs after rejecting", n)
	}
}

func TestTrackRefusals(t *testing.T) {
	d := open(t, parts(t, map[string]string{"body": tracked}))
	if _, err := d.Track(""); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("no author: %v", err)
	}
	if _, err := d.Track("Bo", document.TrackFirstID(2)); !errors.Is(err, diag.ErrInvalid) {
		t.Errorf("a used id: %v", err)
	}
	track, err := d.Track("Bo")
	if err != nil {
		t.Fatal(err)
	}
	p := paragraphs(t, d)[0]
	for name, err := range map[string]error{
		"past the end":   track.DeleteText(p, 3, 99),
		"negative":       track.InsertText(p, -1, "x"),
		"into itself":    track.MoveText(p, 0, 4, p, 2),
		"follows itself": track.MoveParagraph(p, p),
	} {
		if !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
