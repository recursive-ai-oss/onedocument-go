package onedocument_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/render"
)

// shrinking writes a deck with a slide for each text, in one box of 18 pt text
// set to shrink on overflow with the attributes given.
func shrinking(t *testing.T, path string, boxes ...[2]string) {
	t.Helper()
	const a = "http://schemas.openxmlformats.org/drawingml/2006/main"
	p := presentation.New()
	for _, box := range boxes {
		s, err := p.AddSlide(p.Layout("Blank"))
		if err != nil {
			t.Fatal(err)
		}
		shape, err := s.AddTextBox(presentation.Rect{X: 100, Y: 100, Width: 2540000, Height: 508000}, box[0])
		if err != nil {
			t.Fatal(err)
		}
		body := shape.Node().Child("http://schemas.openxmlformats.org/presentationml/2006/main", "txBody").Child(a, "bodyPr")
		for c := range body.Elements() {
			c.Remove()
		}
		if err := body.SetAttr("", "wrap", "square"); err != nil {
			t.Fatal(err)
		}
		if _, err := body.AppendXML(`<normAutofit xmlns="` + a + `"` + box[1] + `/>`); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.SaveFile(path); err != nil {
		t.Fatal(err)
	}
}

// A slide filled from a template and painted has its text fitted to what it now
// holds; the others keep what the file records.
func TestRenderTemplateFitsFilledText(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "t.pptx")
	long := strings.Repeat("words to fill the box ", 6)
	shrinking(t, in, [2]string{"{{ short }}", ` fontScale="50000"`}, [2]string{"{{ long }}", ""},
		[2]string{"Kept", ` fontScale="50000"`}, [2]string{long, ""})
	data := map[string]any{"short": "Short", "long": long}
	size := regexp.MustCompile(`font-size="([0-9.]+)`)
	sizes := func(opts ...onedocument.Option) []string {
		var out []string
		for _, page := range []string{"1", "2", "3", "4"} {
			to := filepath.Join(dir, "out"+page+".svg")
			opts := append([]onedocument.Option{onedocument.WithFonts(exampleFonts()), onedocument.WithPages(page)}, opts...)
			if _, err := onedocument.RenderTemplate(in, data, to, opts...); err != nil {
				t.Fatal(err)
			}
			svg, err := os.ReadFile(to)
			if err != nil {
				t.Fatal(err)
			}
			found := size.FindStringSubmatch(string(svg))
			if found == nil {
				t.Fatalf("no text on page %s: %s", page, svg)
			}
			out = append(out, found[1])
		}
		return out
	}
	got := sizes()
	// 18 pt is 24 px and half of it 12 px.
	if got[0] != "24" || got[1] == "24" || got[2] != "12" || got[3] != "24" {
		t.Errorf("sizes %v", got)
	}
	chosen := sizes(onedocument.WithRenderOptions(render.WithAutofit(layout.AutofitStored)))
	if chosen[0] != "12" || chosen[1] != "24" {
		t.Errorf("with the autofit chosen: %v", chosen)
	}
}
