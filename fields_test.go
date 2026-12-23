package onedocument_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/testfont"
	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/render"
)

// Convert can be asked to update fields: what it paints then is what a file
// that stores those results paints.
func TestConvertUpdatesFields(t *testing.T) {
	fonts := layout.NewFonts()
	if err := fonts.Add(testfont.Build("Calibri")); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	pdf := func(quote, date, name string, opts ...render.Option) []byte {
		d := document.New()
		body, _ := d.Body()
		p, _ := body.AddParagraph("")
		for code, stored := range map[string]string{`QUOTE "new"`: quote} {
			if _, err := p.AddField(code, stored); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := p.AddField(`DATE \@ yyyy`, date); err != nil {
			t.Fatal(err)
		}
		if _, err := p.AddField("FILENAME", name); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		in, out := filepath.Join(dir, "in.docx"), filepath.Join(dir, "out.pdf")
		if err := d.SaveFile(in); err != nil {
			t.Fatal(err)
		}
		options := []onedocument.Option{onedocument.WithFonts(fonts), onedocument.WithRenderOptions(opts...)}
		if _, err := onedocument.Convert(in, out, options...); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	want := pdf("new", "2030", "in.docx")
	if !bytes.Equal(pdf("old", "1999", "x", render.WithUpdatedFields(), render.WithTime(now)), want) {
		t.Error("updating does not paint the computed results")
	}
	if bytes.Equal(pdf("old", "1999", "x"), want) {
		t.Error("the stored results are not painted without asking")
	}
}
