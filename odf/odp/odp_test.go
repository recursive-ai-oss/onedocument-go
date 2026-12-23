package odp_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/odp"
	"recursiveai.org/go/onedocument/presentation"
)

func Example() {
	deck, err := presentation.New()
	if err != nil {
		panic(err)
	}
	s, err := deck.AddSlide(deck.Layout("Blank"))
	if err != nil {
		panic(err)
	}
	if _, err := s.AddTextBox(presentation.Rect{X: 914400, Y: 914400, Width: 3657600, Height: 914400}, "Hello"); err != nil {
		panic(err)
	}

	var file bytes.Buffer
	if _, err := odp.Write(&file, deck); err != nil {
		panic(err)
	}
	back, _, err := odp.ReadBytes(file.Bytes())
	if err != nil {
		panic(err)
	}
	for sh := range back.Slide(0).Shapes() {
		fmt.Println(sh.Text())
	}
	// Output: Hello
}

// sample is a deck with what a round trip has to keep.
func sample(t testing.TB) *presentation.Presentation {
	t.Helper()
	must := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	deck, err := presentation.New()
	must(err)
	s, err := deck.AddSlide(deck.Layout("Blank"))
	must(err)
	at := func(x, y int) presentation.Rect {
		return presentation.Rect{X: drawing.EMU(x) * 360000, Y: drawing.EMU(y) * 360000, Width: 1800000, Height: 720000}
	}
	a, err := s.AddShape("rect", at(1, 1))
	must(err)
	must(a.SetText("first\nsecond"))
	b, err := s.AddShape("ellipse", at(10, 5))
	must(err)
	must(b.SetLink(presentation.Link{URL: "https://example.com/a?b=1&c=<2>"}))
	c, err := s.AddConnector("straightConnector1", drawing.Point{X: 2160000, Y: 720000}, drawing.Point{X: 3600000, Y: 2160000})
	must(err)
	must(c.SetConnections(presentation.Connection{Shape: a.ID(), Site: 3}, presentation.Connection{Shape: b.ID(), Site: 1}))
	table, err := s.AddTable(2, 2, at(1, 8))
	must(err)
	cells, _ := table.Table()
	must(cells.Cell(1, 1).SetText("cell"))
	g1, err := s.AddTextBox(at(8, 8), "in a group")
	must(err)
	g2, err := s.AddShape("triangle", at(14, 8))
	must(err)
	_, err = s.Group(g1, g2)
	must(err)
	must(s.SetNotesText("say this\nthen that"))
	must(s.AddComment(presentation.Comment{Author: "Ada", Text: "check"}))
	return deck
}

// describe says what a slide holds, in the order of its shapes.
func describe(s *presentation.Slide) string {
	var out strings.Builder
	for sh := range s.AllShapes() {
		fmt.Fprintf(&out, "%v %q", sh.Kind(), sh.Text())
		if start, end := sh.Connections(); start.Shape != 0 {
			fmt.Fprintf(&out, " joins %d %d", start.Site, end.Site)
		}
		if table, ok := sh.Table(); ok {
			fmt.Fprintf(&out, " cell %q", table.Cell(1, 1).Text())
		}
		if l, ok := sh.Link(); ok {
			fmt.Fprintf(&out, " link %s", l.URL)
		}
		out.WriteByte('\n')
	}
	fmt.Fprintf(&out, "notes %q\n", s.NotesText())
	for _, c := range s.Comments() {
		fmt.Fprintf(&out, "comment %s %s\n", c.Author, c.Text)
	}
	return out.String()
}

func write(t *testing.T, deck *presentation.Presentation, f format.Format) []byte {
	t.Helper()
	var file bytes.Buffer
	if _, err := odp.Write(&file, deck, odp.WithFormat(f)); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func read(t *testing.T, data []byte) *presentation.Presentation {
	t.Helper()
	deck, loss, err := odp.ReadBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(loss.Losses()) != 0 || len(deck.Defects()) != 0 {
		t.Error(loss.Losses(), deck.Defects())
	}
	return deck
}

func TestRoundTrip(t *testing.T) {
	deck := sample(t)
	want := describe(deck.Slide(0))
	for _, f := range []format.Format{format.ODP, format.OTP, format.FODP} {
		data := write(t, deck, f)
		if !bytes.Equal(data, write(t, deck, f)) {
			t.Error(f, "two writes differ")
		}
		back := read(t, data)
		if got := describe(back.Slide(0)); got != want {
			t.Errorf("%v:\n%s\nwant:\n%s", f, got, want)
		}
		// What was read is written as the file it was.
		if !bytes.Equal(write(t, back, f), data) {
			t.Error(f, "an unchanged file was rewritten")
		}
	}
}

// The presentation has no place for foreign markup or for the settings of a
// program: an unchanged file keeps both, a changed one the settings.
func TestKept(t *testing.T) {
	p, err := odf.OpenBytes(write(t, sample(t), format.ODP))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Set("Configurations2/settings.bin", "application/octet-stream", []byte("mine")); err != nil {
		t.Fatal(err)
	}
	content, err := p.Read(odf.ContentPart)
	if err != nil {
		t.Fatal(err)
	}
	content = bytes.Replace(content, []byte("<draw:page "), []byte(`<draw:page xmlns:x="urn:example" x:kept="yes" `), 1)
	if err := p.Set(odf.ContentPart, "text/xml", content); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	if _, err := p.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	deck := read(t, file.Bytes())
	if !bytes.Equal(write(t, deck, format.ODP), file.Bytes()) {
		t.Error("an unchanged file was rewritten")
	}
	if err := deck.Slide(0).SetNotesText("changed"); err != nil {
		t.Fatal(err)
	}
	out, err := odf.OpenBytes(write(t, deck, format.ODP))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := out.Read("Configurations2/settings.bin"); err != nil || string(b) != "mine" {
		t.Error("settings", string(b), err)
	}
	if got := read(t, write(t, deck, format.ODP)).Slide(0).NotesText(); got != "changed" {
		t.Error("notes", got)
	}
}

func TestPassword(t *testing.T) {
	var file bytes.Buffer
	if _, err := odp.Write(&file, sample(t), odp.WithPassword("secret")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := odp.ReadBytes(file.Bytes()); !errors.Is(err, diag.ErrPassword) {
		t.Error(err)
	}
	if _, _, err := odp.ReadBytes(file.Bytes(), odp.WithPassword("secret")); err != nil {
		t.Error(err)
	}
}

// flat makes a flat presentation of the content of its body, on one master.
func flat(body string) []byte {
	return []byte(`<?xml version="1.0" encoding="UTF-8"?><office:document` + odf.Declarations() +
		` office:version="1.3" office:mimetype="` + odf.MediaPresentation + `"><office:master-styles>` +
		`<style:master-page style:name="M"/></office:master-styles><office:body><office:presentation>` + body +
		`</office:presentation></office:body></office:document>`)
}

func page(shapes string) []byte {
	return flat(`<draw:page draw:name="p" draw:master-page-name="M">` + shapes + `</draw:page>`)
}

func TestHostile(t *testing.T) {
	at := ` svg:x="1cm" svg:y="1cm" svg:width="2cm" svg:height="2cm"`
	for name, c := range map[string]struct {
		file  []byte
		limit bool // refused as past a limit; else read or refused, not hung
	}{
		"deep groups": {page(strings.Repeat("<draw:g>", 5000) + strings.Repeat("</draw:g>", 5000)), false},
		"a huge table": {page(`<draw:frame` + at + `><table:table><table:table-column table:number-columns-repeated="2000000000"/>` +
			`<table:table-row table:number-rows-repeated="2000000000"><table:table-cell table:number-columns-repeated="2000000000"/>` +
			`</table:table-row></table:table></draw:frame>`), true},
		"a huge run of spaces": {page(`<draw:frame` + at + `><draw:text-box><text:p>` +
			strings.Repeat(`<text:s text:c="2000000000"/>`, 100) + `</text:p></draw:text-box></draw:frame>`), false},
		"a formula of itself": {page(`<draw:custom-shape` + at + `><draw:enhanced-geometry svg:viewBox="0 0 10 10" ` +
			`draw:enhanced-path="M ?a ?a L 10 10 N"><draw:equation draw:name="a" draw:formula="?a+?a+?a"/></draw:enhanced-geometry></draw:custom-shape>`), false},
	} {
		_, _, err := odp.ReadBytes(c.file)
		var limit *diag.LimitError
		if c.limit && !errors.As(err, &limit) {
			t.Error(name, err)
		}
	}
}

// A link that would run something is carried neither way.
func TestScriptLink(t *testing.T) {
	deck, _, err := odp.ReadBytes(page(`<draw:frame svg:width="2cm" svg:height="2cm"><draw:text-box><text:p>` +
		`<text:a xlink:href="javascript:alert(1)">run</text:a></text:p></draw:text-box></draw:frame>`))
	if err != nil {
		t.Fatal(err)
	}
	for sh := range deck.Slide(0).Shapes() {
		if sh.Text() != "run" {
			t.Error(sh.Text())
		}
	}
	var file bytes.Buffer
	if _, err := deck.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(write(t, deck, format.FODP), []byte("javascript")) {
		t.Error("the link was written")
	}
}

// The text of a notes page without a body placeholder is still the notes.
func TestNotesWithoutPlaceholder(t *testing.T) {
	deck := sample(t)
	n := deck.Slide(0).Notes()
	if err := n.SetShapeTree(`<p:spTree><p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>` +
		`<p:sp><p:nvSpPr><p:cNvPr id="2" name="Notes"/><p:cNvSpPr/><p:nvPr/></p:nvSpPr><p:spPr/>` +
		`<p:txBody><a:bodyPr/><a:p><a:r><a:t>loose</a:t></a:r></a:p></p:txBody></p:sp></p:spTree>`); err != nil {
		t.Fatal(err)
	}
	if got := read(t, write(t, deck, format.ODP)).Slide(0).NotesText(); got != "loose" {
		t.Error(got)
	}
}

func FuzzRead(f *testing.F) {
	var file bytes.Buffer
	odp.Write(&file, sample(f), odp.WithFormat(format.FODP))
	f.Add(file.Bytes())
	file.Reset()
	odp.Write(&file, sample(f))
	f.Add(file.Bytes())
	f.Add(page(`<draw:path svg:width="1cm" svg:height="1cm" svg:viewBox="0 0 10 10" svg:d="M0 0C1 1 2 2 3 3A1 1 0 0 1 4 4Z"/>` +
		`<draw:connector draw:start-shape="x" draw:start-glue-point="9"/>`))
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := diag.Limits{MaxCells: 10_000, MaxTotalSize: 1 << 22, MaxPartSize: 1 << 20, MaxXMLNodes: 1 << 16}
		odp.ReadBytes(data, odp.WithLimits(lim))
	})
}
