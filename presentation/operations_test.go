package presentation_test

import (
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
