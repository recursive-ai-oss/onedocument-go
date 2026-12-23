package presentation_test

import (
	"bytes"
	"fmt"
	"testing"

	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/textops"
)

func ExamplePresentation_SplitEvery() {
	p, _ := presentation.New()
	for range 3 {
		p.AddSlide(p.Layout("Blank"))
	}
	pieces, err := p.SplitEvery(2)
	fmt.Println(err, len(pieces), pieces[0].SlideCount(), pieces[1].SlideCount(), p.SlideCount())
	// Output: <nil> 2 2 1 3
}

func TestProtectAndFind(t *testing.T) {
	p, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Protect("secret"); err != nil {
		t.Fatal(err)
	}
	if err := p.CheckPassword("secret"); err != nil {
		t.Error(err)
	}
	if p.CheckPassword("wrong") == nil {
		t.Error("a wrong password matched")
	}
	if err := p.Unprotect(); err != nil || p.Protected() {
		t.Error("still protected", err)
	}
	if hits, err := p.Find(textops.Query{Find: "nothing"}); err != nil || len(hits) != 0 {
		t.Error(hits, err)
	}
}

// The notes master is one of the masters a search goes through (ECMA-376
// Part 1, 19.3.1.27).
func TestFindInNotesMaster(t *testing.T) {
	p, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	s, err := p.AddSlide(p.Layout("Title Slide"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetNotesText("a note"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.NotesMaster().AddTextBox(presentation.Rect{Width: 100, Height: 100}, "Mark"); err != nil {
		t.Fatal(err)
	}
	hits, err := p.Find(textops.Query{Find: "Mark"}, presentation.MasterPart)
	if err != nil || len(hits) != 1 || hits[0].Where != "notes master" {
		t.Fatal(hits, err)
	}
}

var onePixel = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde\x00\x00\x00\x0cIDATx\x9cc\xf8\xcf\xc0\x00\x00\x03\x01\x01\x00\xc9\xfe\x92\xef\x00\x00\x00\x00IEND\xaeB`\x82")

func TestInsertSlidesReportsAndCommits(t *testing.T) {
	make1 := func() (*presentation.Presentation, *presentation.Slide) {
		p, err := presentation.New()
		if err != nil {
			t.Fatal(err)
		}
		s, err := p.AddSlide(p.Layout("Title Slide"))
		if err != nil {
			t.Fatal(err)
		}
		return p, s
	}
	_, other := make1()
	if _, err := other.AddPicture(onePixel, presentation.Rect{Width: 100, Height: 100}); err != nil {
		t.Fatal(err)
	}
	p, _ := make1()
	added, err := p.InsertSlides([]*presentation.Slide{other}, -1, presentation.UseDestinationFormatting)
	if err != nil || len(added.Slides) != 1 || added.Images != 1 || added.Masters != 0 {
		t.Fatal(added, err)
	}
	s := added.Slides[0]
	var refs []presentation.Reference
	for sh := range s.AllShapes() {
		r, err := sh.References()
		if err != nil {
			t.Fatal(err)
		}
		refs = append(refs, r...)
	}
	if len(refs) != 1 || refs[0].Part == nil || refs[0].External {
		t.Fatal(refs)
	}
	box, err := s.AddTextBox(presentation.Rect{Width: 100, Height: 100}, "committed text")
	if err != nil || box == nil {
		t.Fatal(err)
	}
	if err := p.Commit(); err != nil {
		t.Fatal(err)
	}
	found := false
	for part := range p.Package().Parts() {
		if data, err := part.Data(); err == nil && bytes.Contains(data, []byte("committed text")) {
			found = true
		}
	}
	if !found {
		t.Error("the edit is not in the package")
	}
}
