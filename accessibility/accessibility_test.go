package accessibility

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/presentation"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// png is the signature and header of a picture; its pixels are never read.
var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x02\x00\x00\x00\x90wS\xde")

func written(t testing.TB, w io.WriterTo) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := w.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func sampleDocument(t testing.TB) []byte {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("Total:     9")
	if _, err := p.AddPicture(document.Picture{Data: png}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddContentControl(document.ControlDefinition{}, "value"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddHyperlink("click here", "https://example.com/"); err != nil {
		t.Fatal(err)
	}
	return written(t, d)
}

func sampleWorkbook(t testing.TB) []byte {
	w := spreadsheet.New()
	s := w.SheetAt(0)
	s.Cell("A1").SetNumber(-1)
	s.Cell("A1").SetStyle(spreadsheet.Style{NumberFormat: "0;[Red]0"})
	if err := s.AddPicture(spreadsheet.Ref{Row: 2, Col: 2}, spreadsheet.Picture{Data: png, Extension: "png", ContentType: "image/png", Width: 9, Height: 9}); err != nil {
		t.Fatal(err)
	}
	return written(t, w)
}

func sampleSlides(t testing.TB) []byte {
	p, err := presentation.New()
	if err != nil {
		t.Fatal(err)
	}
	var layout *presentation.Layout
	for m := range p.Masters() {
		for l := range m.Layouts() {
			if layout == nil {
				layout = l
			}
		}
	}
	s, err := p.AddSlide(layout)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddPicture(png, presentation.Rect{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTable(2, 2, presentation.Rect{}); err != nil {
		t.Fatal(err)
	}
	return written(t, p)
}

type opened struct {
	file  io.WriterTo
	check func(...Option) (*Report, error)
}

// open opens data as each kind that accepts it.
func open(data []byte) []opened {
	lim := diag.Limits{}
	var out []opened
	if d, err := document.OpenBytes(data, document.WithLimits(lim)); err == nil {
		out = append(out, opened{d, func(o ...Option) (*Report, error) { return CheckDocument(d, o...) }})
	}
	if w, err := spreadsheet.OpenBytes(data, spreadsheet.WithLimits(lim)); err == nil {
		out = append(out, opened{w, func(o ...Option) (*Report, error) { return CheckWorkbook(w, o...) }})
	}
	if p, err := presentation.OpenBytes(data, presentation.WithLimits(lim)); err == nil {
		out = append(out, opened{p, func(o ...Option) (*Report, error) { return CheckPresentation(p, o...) }})
	}
	return out
}

func rules(r *Report) []Rule {
	var out []Rule
	for _, f := range r.Findings {
		out = append(out, f.Rule)
	}
	return out
}

// Every fix a finding offers must take its finding away once saved.
func TestFixes(t *testing.T) {
	for name, data := range map[string][]byte{"document": sampleDocument(t), "workbook": sampleWorkbook(t), "slides": sampleSlides(t)} {
		first, err := open(data)[0].check()
		if err != nil {
			t.Fatal(err)
		}
		if len(first.Findings) == 0 {
			t.Fatalf("%s: no findings", name)
		}
		for i, finding := range first.Findings {
			for _, kind := range finding.Fixes() {
				file := open(data)[0]
				report, err := file.check()
				if err != nil {
					t.Fatal(err)
				}
				fix := map[FixKind]Fix{FixDecorative: MarkDecorative(), FixHeaderRow: SetHeaderRow(), FixAltText: SetAltText(`A "red" <dot>`),
					FixTitle: SetTitle("Sales"), FixLanguage: SetLanguage("en-GB"), FixName: SetName("Client")}[kind]
				if err := report.Findings[i].Apply(fix); err != nil {
					t.Fatalf("%s %s %s: %v", name, finding.Rule, kind, err)
				}
				after, err := open(written(t, file.file))[0].check()
				if err != nil {
					t.Fatal(err)
				}
				if got, want := len(after.Findings), len(first.Findings)-1; got != want {
					t.Errorf("%s %s %s: %v after, from %v", name, finding.Rule, kind, rules(after), rules(first))
				}
			}
		}
	}
}

func TestFixRefused(t *testing.T) {
	r, err := open(sampleDocument(t))[0].check(Only(DocumentTitle))
	if err != nil || len(r.Findings) != 1 {
		t.Fatal(r, err)
	}
	if err := r.Findings[0].Apply(MarkDecorative()); !errors.Is(err, diag.ErrUnsupported) {
		t.Error("wrong kind:", err)
	}
	if err := r.Findings[0].Apply(SetTitle(" ")); !errors.Is(err, diag.ErrInvalid) {
		t.Error("empty text:", err)
	}
}

func TestSelectionAndLimit(t *testing.T) {
	file := open(sampleDocument(t))[0]
	all, err := file.check()
	if err != nil {
		t.Fatal(err)
	}
	none, _ := file.check(Except(rules(all)...))
	if len(none.Findings) != 0 {
		t.Error("left after Except:", rules(none))
	}
	d := document.New()
	body, _ := d.Body()
	for range 3 {
		body.AddParagraph("a     b")
	}
	r, _ := CheckDocument(d, Only(SpacingCharacters), MaxPerRule(2))
	if len(r.Findings) != 2 || len(r.Skipped) != 1 {
		t.Error(rules(r), r.Skipped)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := CheckDocumentContext(ctx, d); !errors.Is(err, context.Canceled) {
		t.Error("cancelled:", err)
	}
}

func TestTextRules(t *testing.T) {
	for text, want := range map[string]bool{"photo.JPG": true, `C:\a\dot`: true, "/tmp/x": true, "report.docx": true,
		"Sales grew by 4.5": false, "Fruit, e.g.": false, "A cat.": false} {
		if looksLikeFile(text) != want {
			t.Errorf("looksLikeFile(%q) = %v", text, !want)
		}
	}
	for code, want := range map[string]bool{"0;[Red]0": true, "0;[Red]-0": false, "0;[Red](0)": false, "[Red]0": false,
		`0;[Red]"-"0`: true, `0;[Red]\-0`: true, `0";[Red]"`: false, "0;[Red": false} {
		if redOnly(code) != want {
			t.Errorf("redOnly(%q) = %v", code, !want)
		}
	}
	if !vagueLink("Read  more…", "") || !vagueLink("example.com/a/", "example.com/a") || vagueLink("Where to vote here", "") {
		t.Error("vagueLink")
	}
	if got := blankLine([][]bool{{false, true}, {false, true}}, 2); !got {
		t.Error("blank column")
	}
	if !slices.ContainsFunc(Rules(), func(r RuleInfo) bool { return r.Rule == MediaCaptions && r.Severity == Warning }) {
		t.Error("rules")
	}
}

func FuzzCheck(f *testing.F) {
	f.Add(sampleDocument(f))
	f.Add(sampleWorkbook(f))
	f.Add(sampleSlides(f))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, file := range open(data) {
			report, err := file.check()
			if err != nil {
				continue
			}
			for _, finding := range report.Findings {
				for _, kind := range finding.Fixes() {
					_ = finding.Apply(Fix{kind, "text"})
				}
			}
		}
	})
}

// The text of a box stands on whatever lies under it, and a fix leaves the
// other parts of the package as they were.
func TestBackdropAndUntouchedParts(t *testing.T) {
	p, err := presentation.OpenBytes(sampleSlides(t))
	if err != nil {
		t.Fatal(err)
	}
	for s := range p.Slides() {
		if _, err := s.AddPicture(png, presentation.Rect{Width: 1000, Height: 1000}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddTextBox(presentation.Rect{X: 10, Y: 10, Width: 100, Height: 100}, "over the picture"); err != nil {
			t.Fatal(err)
		}
	}
	r, err := CheckPresentation(p, Only(ContrastLow))
	if err != nil || len(r.Findings) != 0 || len(r.Skipped) != 1 {
		t.Fatal("over a picture:", r, err)
	}

	data := sampleDocument(t)
	d, _ := document.OpenBytes(data)
	r, _ = CheckDocument(d, Only(DocumentTitle))
	if err := r.Findings[0].Apply(SetTitle("T")); err != nil {
		t.Fatal(err)
	}
	after, _ := document.OpenBytes(written(t, d))
	before, _ := document.OpenBytes(data)
	for part := range before.Package().Parts() {
		if part.Name() == "/docProps/core.xml" {
			continue
		}
		was, _ := part.Data()
		now, err := after.Package().Part(part.Name()).Data()
		if err != nil || !bytes.Equal(was, now) {
			t.Error("changed:", part.Name(), err)
		}
	}
}

func TestEveryRuleIsDescribed(t *testing.T) {
	for _, r := range Rules() {
		if r.Name == "" || r.Description == "" {
			t.Errorf("%s is not described", r.Rule)
		}
	}
}
