package slides_test

import (
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/layout/slides"
	"recursiveai.org/go/onedocument/presentation"
)

const nsA = "http://schemas.openxmlformats.org/drawingml/2006/main"

// fitted lays out a box of 200 by 40 points of 18 pt text with the autofit
// element given, and returns the height of the box and the size of its text.
func fitted(t *testing.T, autofit, anchor, text string, options ...slides.Option) (box layout.Rect, size layout.Length, last layout.Length) {
	t.Helper()
	p, s := deck(t)
	shape, err := s.AddTextBox(rect(100, 100, 200, 40), text)
	if err != nil {
		t.Fatal(err)
	}
	body := shape.Node().Child("http://schemas.openxmlformats.org/presentationml/2006/main", "txBody").Child(nsA, "bodyPr")
	for c := range body.Elements() {
		c.Remove()
	}
	if err := body.SetAttr("", "anchor", anchor); err != nil {
		t.Fatal(err)
	}
	if err := body.SetAttr("", "wrap", "square"); err != nil {
		t.Fatal(err)
	}
	if _, err := body.AppendXML(autofit); err != nil {
		t.Fatal(err)
	}
	result, err := slides.Layout(p, append(options, slides.WithFonts(fonts(t)))...)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range result.Pages[0].Blocks {
		if o, ok := b.Source.(*slides.Object); ok {
			box = o.Box
		}
		for _, l := range b.Lines {
			size, last = l.Runs[0].Style.Size, l.Top+l.Height
		}
	}
	return box, size, last
}

func rect(x, y, w, h int) presentation.Rect { return box(x, y, w, h) }

func TestAutofit(t *testing.T) {
	long := strings.Repeat("words to fill the box ", 8)
	const shrink = `<normAutofit xmlns="` + nsA + `"/>`
	b, size, last := fitted(t, shrink, "t", long)
	if size >= layout.Pt(18) || last > b.Y+b.Height || b.Height != layout.Pt(40) {
		t.Errorf("shrunk to %v pt, ending at %v in a box ending at %v", size.Points(), last.Points(), (b.Y + b.Height).Points())
	}
	if _, size, _ := fitted(t, shrink, "t", long, slides.WithAutofit(layout.AutofitStored)); size != layout.Pt(18) {
		t.Errorf("stored only: %v pt", size.Points())
	}
	if _, size, _ := fitted(t, shrink, "t", "short"); size != layout.Pt(18) {
		t.Errorf("text that fits: %v pt", size.Points())
	}
	const stored = `<normAutofit xmlns="` + nsA + `" fontScale="50000"/>`
	if _, size, _ := fitted(t, stored, "t", long); size != layout.Pt(9) {
		t.Errorf("stored scale: %v pt", size.Points())
	}
	if _, size, _ := fitted(t, stored, "t", "short", slides.WithAutofit(layout.AutofitComputed)); size != layout.Pt(18) {
		t.Errorf("computed over a stored scale: %v pt", size.Points())
	}

	const grow = `<spAutoFit xmlns="` + nsA + `"/>`
	for anchor, top := range map[string]func(h layout.Length) layout.Length{
		"t":   func(layout.Length) layout.Length { return layout.Pt(100) },
		"ctr": func(h layout.Length) layout.Length { return layout.Pt(100) - (h-layout.Pt(40))/2 },
		"b":   func(h layout.Length) layout.Length { return layout.Pt(140) - h },
	} {
		b, size, last := fitted(t, grow, anchor, long)
		if size != layout.Pt(18) || b.Height <= layout.Pt(40) || b.Y != top(b.Height) || last > b.Y+b.Height {
			t.Errorf("anchor %s: box %v, text of %v pt ending at %v", anchor, b, size.Points(), last.Points())
		}
	}
	if b, _, _ := fitted(t, grow, "t", "short"); b.Height != layout.Pt(40) {
		t.Errorf("a stored height that holds the text: %v pt", b.Height.Points())
	}
	if b, _, _ := fitted(t, grow, "t", "short", slides.WithAutofit(layout.AutofitComputed)); b.Height >= layout.Pt(40) {
		t.Errorf("computed: %v pt", b.Height.Points())
	}
	if b, _, _ := fitted(t, grow, "t", long, slides.WithAutofit(layout.AutofitStored)); b.Height != layout.Pt(40) {
		t.Errorf("stored only: %v pt", b.Height.Points())
	}
}

func TestDateFields(t *testing.T) {
	p, s := deck(t)
	shape, err := s.AddTextBox(rect(0, 0, 500, 100), "x")
	if err != nil {
		t.Fatal(err)
	}
	para := shape.Node().Child("http://schemas.openxmlformats.org/presentationml/2006/main", "txBody").Child(nsA, "p")
	if _, err := para.AppendXML(`<fld xmlns="` + nsA + `" id="{00000000-0000-0000-0000-000000000001}" type="datetime4"><t>stored</t></fld>`); err != nil {
		t.Fatal(err)
	}
	for want, options := range map[string][]slides.Option{
		"xstored":           nil,
		"xFebruary 3, 2027": {slides.WithTime(time.Date(2027, 2, 3, 9, 5, 0, 0, time.UTC))},
	} {
		result, err := slides.Layout(p, append(options, slides.WithFonts(fonts(t)))...)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(lines(result.Pages[0]), "|"); !strings.Contains(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
