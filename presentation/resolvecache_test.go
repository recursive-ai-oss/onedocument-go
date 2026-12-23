package presentation_test

import (
	"fmt"
	"reflect"
	"sync"
	"testing"

	"recursiveai.org/go/onedocument/presentation"
)

func deck(tb testing.TB, slides int) *presentation.Presentation {
	tb.Helper()
	p := presentation.New()
	for i := range slides {
		s, err := p.AddSlide(p.Layout("Title Slide"))
		if err != nil {
			tb.Fatal(err)
		}
		for shape := range s.Shapes() {
			if err := shape.SetText(fmt.Sprintf("Slide %d", i)); err != nil {
				tb.Fatal(err)
			}
		}
	}
	return p
}

func ExampleResolveCache() {
	p := presentation.New()
	for range 2 {
		s, _ := p.AddSlide(p.Layout("Title Slide"))
		for shape := range s.Shapes() {
			_ = shape.SetText("Hello")
			break
		}
	}
	// The layout and master of the slides are read once.
	var resolutions presentation.ResolveCache
	for s := range p.Slides() {
		r := resolutions.Resolve(s)
		for shape := range s.Shapes() {
			if text, ok := r.Text(shape); ok && len(text.Paragraphs[0].Runs) > 0 {
				fmt.Println(text.Paragraphs[0].Runs[0].Text)
			}
		}
	}
	// Output:
	// Hello
	// Hello
}

func TestResolveCacheAnswerAsResolveDoes(t *testing.T) {
	p := deck(t, 8)
	var shared presentation.ResolveCache
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range p.Slides() {
				want, got := s.Resolve(), shared.Resolve(s)
				if got != shared.Resolve(s) {
					t.Error("a surface was resolved twice")
				}
				for shape := range s.Shapes() {
					a, _ := want.Text(shape)
					b, _ := got.Text(shape)
					if !reflect.DeepEqual(a, b) || !reflect.DeepEqual(want.TextStyles(shape), got.TextStyles(shape)) ||
						!reflect.DeepEqual(want.Shape(shape), got.Shape(shape)) {
						t.Errorf("%s reads differently", shape.Name())
					}
				}
			}
		}()
	}
	wg.Wait()
}

// What a layout and master give is read once, however many slides use them.
func TestResolveCacheShareTheMaster(t *testing.T) {
	p := deck(t, 2)
	first, second := p.Slide(0), p.Slide(1)
	alone := testing.AllocsPerRun(20, func() { first.Resolve() })
	shared := testing.AllocsPerRun(20, func() {
		var r presentation.ResolveCache
		r.Resolve(first)
		r.Resolve(second)
	})
	if shared > 1.6*alone {
		t.Errorf("two slides of one layout allocate %v times, one slide %v", shared, alone)
	}
}
