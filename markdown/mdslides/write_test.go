package mdslides_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/markdown"
	"recursiveai.org/go/onedocument/markdown/mdslides"
	"recursiveai.org/go/onedocument/presentation"
)

func deck() (*presentation.Presentation, *presentation.Slide) {
	p, err := presentation.New()
	if err != nil {
		panic(err)
	}
	s, err := p.AddSlide(p.Layout("Title Only"))
	if err != nil {
		panic(err)
	}
	if err := s.SetNotesText("Say <hello>"); err != nil {
		panic(err)
	}
	return p, s
}

func ExampleWrite() {
	p, _ := deck()
	if _, err := mdslides.Write(os.Stdout, p); err != nil {
		panic(err)
	}
	// Output:
	// ## Slide 1
	//
	// ### Notes
	//
	// Say \<hello\>
}

func TestHiddenSlides(t *testing.T) {
	p, s := deck()
	if err := s.SetHidden(true); err != nil {
		t.Fatal(err)
	}
	for _, include := range []bool{false, true} {
		var opts []markdown.WriteOption
		if include {
			opts = append(opts, markdown.IncludeHidden())
		}
		var b bytes.Buffer
		loss, err := mdslides.Write(&b, p, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(b.String(), "hello"); got != include {
			t.Errorf("include %v: %s", include, b.String())
		}
		reported := false
		for _, l := range loss.Losses() {
			reported = reported || strings.HasPrefix(l.Code, "markdown.hidden")
		}
		if reported == include {
			t.Errorf("include %v: %v", include, loss.Losses())
		}
	}
}
