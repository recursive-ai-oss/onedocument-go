package odt_test

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/odf"
	"recursiveai.org/go/onedocument/odf/odt"
)

const ns = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" ` +
	`xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"`

func flat(styles, body string) []byte {
	return []byte(`<office:document ` + ns + ` office:mimetype="` + odf.MediaText + `"><office:styles>` + styles +
		`</office:styles><office:body><office:text>` + body + `</office:text></office:body></office:document>`)
}

func sample(t testing.TB, lines ...string) *document.Document {
	t.Helper()
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range lines {
		if _, err := body.AddParagraph(s); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func text(t testing.TB, d *document.Document) string {
	t.Helper()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for p := range body.Paragraphs() {
		lines = append(lines, p.Text())
	}
	return strings.Join(lines, "|")
}

func TestRoundTrip(t *testing.T) {
	for _, f := range []format.Format{format.ODT, format.OTT, format.FODT} {
		var a, b bytes.Buffer
		for _, w := range []*bytes.Buffer{&a, &b} {
			losses, err := odt.Write(w, sample(t, "One", "Two  spaces "), odt.WithFormat(f))
			if err != nil || !losses.Lossless() {
				t.Fatal(f, err, losses.Losses())
			}
		}
		if !bytes.Equal(a.Bytes(), b.Bytes()) {
			t.Error(f, "the bytes differ from run to run")
		}
		d, losses, err := odt.ReadBytes(a.Bytes())
		if err != nil || !losses.Lossless() || len(d.Defects()) != 0 {
			t.Fatal(f, err, losses.Losses(), d.Defects())
		}
		if got := text(t, d); got != "One|Two  spaces " {
			t.Errorf("%v: %q", f, got)
		}
		if want := map[bool]format.Format{false: format.DOCX, true: format.DOTX}[f == format.OTT]; d.Format() != want {
			t.Errorf("%v: read as %v", f, d.Format())
		}
	}
}

func TestFile(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.ott")
	if _, err := odt.WriteFile(name, sample(t, "kept")); err != nil {
		t.Fatal(err)
	}
	d, _, err := odt.ReadFile(name)
	if err != nil || text(t, d) != "kept" || d.Format() != format.DOTX {
		t.Fatal(err)
	}
}

func TestPassword(t *testing.T) {
	var out bytes.Buffer
	if _, err := odt.Write(&out, sample(t, "classified"), odt.WithPassword("pw")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := odt.ReadBytes(out.Bytes()); !errors.Is(err, diag.ErrPassword) {
		t.Fatalf("without a password: %v", err)
	}
	d, _, err := odt.ReadBytes(out.Bytes(), odt.WithPassword("pw"))
	if err != nil || text(t, d) != "classified" {
		t.Fatal(err)
	}
	_, err = odt.Write(io.Discard, d, odt.WithPassword("pw"), odt.WithFormat(format.FODT))
	if !errors.Is(err, diag.ErrInvalid) {
		t.Fatalf("flat: %v", err)
	}
}

func TestRepairsAreDefects(t *testing.T) {
	d, _, err := odt.ReadBytes(flat("", `<text:p text:style-name="none">x</text:p>`))
	if err != nil {
		t.Fatal(err)
	}
	if x := d.Defects(); len(x) != 1 || x[0].Code != "odt.missing-style" {
		t.Fatal(x)
	}
}

// What a file can make endless ends: parents of styles that loop or go on, and
// lists that continue one another.
func TestEndlessChains(t *testing.T) {
	var styles strings.Builder
	style := func(name, parent string) {
		styles.WriteString(`<style:style style:name="` + name + `" style:family="paragraph" style:parent-style-name="` + parent + `" style:next-style-name="` + parent + `"/>`)
	}
	style("self", "self")
	style("a", "b")
	style("b", "a")
	for i := range 500 {
		style("c"+strings.Repeat("x", i), "c"+strings.Repeat("x", i+1))
	}
	styles.WriteString(`<text:list-style style:name="L"><text:list-level-style-number text:level="1" style:num-format="1"/></text:list-style>`)
	list := func(id, continues string) string {
		return `<text:list xml:id="` + id + `" text:style-name="L" text:continue-list="` + continues + `"><text:list-item><text:p>` + id + `</text:p></text:list-item></text:list>`
	}
	body := `<text:p text:style-name="self">s</text:p><text:p text:style-name="a">a</text:p><text:p text:style-name="c">c</text:p>` +
		list("p", "p") + list("q", "r") + list("r", "q")
	d, _, err := odt.ReadBytes(flat(styles.String(), body))
	if err != nil {
		t.Fatal(err)
	}
	if got := text(t, d); got != "s|a|c|p|q|r" {
		t.Errorf("%q", got)
	}
	if _, err := odt.Write(io.Discard, d); err != nil {
		t.Fatal(err)
	}
}

// Many styles of one display name get ids of their own.
func TestSameNames(t *testing.T) {
	var styles strings.Builder
	for i := range 3 {
		styles.WriteString(`<style:style style:name="s` + strings.Repeat("x", i) + `" style:display-name="Same" style:family="paragraph"/>`)
	}
	d, _, err := odt.ReadBytes(flat(styles.String(), `<text:p text:style-name="sxx">x</text:p>`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := d.Body()
	p, _ := body.Paragraph(0)
	if got := p.StyleID(); got != "Same2" {
		t.Errorf("%q", got)
	}
}

func TestLimits(t *testing.T) {
	for name, body := range map[string]string{
		"spaces": `<text:p><text:s text:c="2000000000"/></text:p>`,
		"cells": `<table:table><table:table-column table:number-columns-repeated="1000000"/><table:table-row table:number-rows-repeated="1000000">` +
			`<table:table-cell table:number-columns-repeated="1000000"><text:p>x</text:p></table:table-cell></table:table-row></table:table>`,
		"depth": strings.Repeat(`<text:list><text:list-item>`, 200) + strings.Repeat(`</text:list-item></text:list>`, 200),
	} {
		_, _, err := odt.ReadBytes(flat("", body), odt.WithLimits(diag.Limits{MaxPartSize: 1 << 20}))
		if !errors.Is(err, diag.ErrLimit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A document without a numbering part numbers its list paragraphs at the first
// level, and keeps those numbers in OpenDocument.
func TestImpliedListIsWritten(t *testing.T) {
	d := sample(t, "one", "between", "two")
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	i := 0
	for p := range body.Paragraphs() {
		if i != 1 {
			const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
			if _, err := p.Node().PrependXML(`<w:pPr ` + w + `><w:numPr><w:ilvl w:val="0"/><w:numId w:val="` +
				strconv.Itoa(5+i) + `"/></w:numPr></w:pPr>`); err != nil {
				t.Fatal(err)
			}
		}
		i++
	}
	var out bytes.Buffer
	if _, err := odt.Write(&out, d, odt.WithFormat(format.FODT)); err != nil {
		t.Fatal(err)
	}
	read, _, err := odt.ReadBytes(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	back, err := read.Body()
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for p := range back.Paragraphs() {
		label, _ := p.ListLabel()
		labels = append(labels, label.Text)
	}
	if got := strings.Join(labels, "|"); got != "1.||2." {
		t.Errorf("labels %q", got)
	}
}
