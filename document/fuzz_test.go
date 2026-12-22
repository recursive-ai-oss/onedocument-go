package document_test

import (
	"errors"
	"io"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
)

// resolveAll walks everything the package resolves.
func resolveAll(d *document.Document) error {
	stories, err := d.Stories()
	if err != nil {
		return err
	}
	if _, err := d.Revisions(); err != nil {
		return err
	}
	for _, s := range stories {
		for p := range s.ParagraphsIn(document.Marked) {
			p.Segments()
			p.TextIn(document.Original)
		}
		for p := range s.Paragraphs() {
			p.Format()
			p.MarkFormat()
			p.ListLabel()
			for r := range p.Runs() {
				r.Format()
			}
			for _, it := range p.Items() {
				it.Drawing()
			}
		}
		var tables func(document.Table)
		tables = func(t document.Table) {
			t.Format()
			for c := range t.Logical().Cells() {
				c.Format()
				for inner := range c.Tables() {
					tables(inner)
				}
			}
		}
		for t := range s.Tables() {
			tables(t)
		}
	}
	sections, err := d.Sections()
	if err != nil {
		return err
	}
	for _, s := range sections {
		s.Setup()
		s.Header(document.DefaultHeader)
		for range s.Blocks() {
		}
	}
	return d.WriteText(io.Discard)
}

func FuzzOpen(f *testing.F) {
	f.Add(`<w:p><w:r><w:t>a</w:t></w:r></w:p>`, styled, listed)
	f.Add(sample+"<w:tr>"+tc(`<w:vMerge/><w:gridSpan w:val="2"/>`, "a")+tc(`<w:hMerge/>`, "b")+"</w:tr></w:tbl>"+item(1, 2), tableStyles, listed)
	f.Add(`<w:p><w:pPr><w:pStyle w:val="Loop"/><w:sectPr><w:headerReference r:id="rIdH"/><w:cols w:num="3" w:equalWidth="0"/></w:sectPr></w:pPr></w:p>`,
		`<w:style w:styleId="Loop"><w:basedOn w:val="Loop"/><w:link w:val="Loop"/></w:style>`,
		`<w:abstractNum w:abstractNumId="0"><w:numStyleLink w:val="N"/></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>`)
	f.Add(tracked, "", "")
	f.Fuzz(func(t *testing.T, body, styles, numbering string) {
		data := parts(t, map[string]string{"body": body, "styles": styles, "numbering": numbering, "header": "<w:p/>"})
		d, err := document.OpenBytes(data)
		if err != nil {
			return
		}
		if err := resolveAll(d); err != nil && !errors.Is(err, diag.ErrFormat) && !errors.Is(err, diag.ErrLimit) {
			t.Error(err)
		}
		// Resolving whatever is tracked must not fail the process; a file
		// can be too odd to edit, which is an error.
		for _, resolve := range []func(*document.Document) error{(*document.Document).AcceptAll, (*document.Document).RejectAll} {
			if d, err := document.OpenBytes(data); err == nil && resolve(d) == nil {
				if _, err := d.WriteTo(io.Discard); err != nil {
					t.Error(err)
				}
			}
		}
	})
}

func TestLimits(t *testing.T) {
	data := parts(t, map[string]string{"body": strings.Repeat(sample+"<w:tr><w:tc>", 4) + strings.Repeat("</w:tc></w:tr></w:tbl>", 4)})
	for name, limits := range map[string]diag.Limits{
		"MaxXMLDepth":      {MaxXMLDepth: 8},
		"MaxXMLAttributes": {MaxXMLAttributes: 2},
		"MaxXMLNodes":      {MaxXMLNodes: 10},
		"MaxXMLNameLength": {MaxXMLNameLength: 6},
		"MaxPartSize":      {MaxPartSize: 100},
		"MaxParts":         {MaxParts: 1},
	} {
		d, err := document.OpenBytes(data, document.WithLimits(limits))
		if err == nil {
			_, err = d.Body()
		}
		var limit *diag.LimitError
		if !errors.As(err, &limit) || limit.Limit != name {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// What a file states cannot make the package do unbounded work.
func TestHostileValues(t *testing.T) {
	const huge = `<w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:start w:val="2147483647"/><w:numFmt w:val="upperRoman"/><w:lvlText w:val="LONG"/></w:lvl></w:abstractNum>` +
		`<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>`
	body := item(1, 0) + sample + `<w:tr><w:trPr><w:gridBefore w:val="2000000000"/></w:trPr>` + tc(`<w:gridSpan w:val="2000000000"/>`, "a") + `</w:tr></w:tbl>`
	d := open(t, parts(t, map[string]string{"body": body, "numbering": strings.Replace(huge, "LONG", strings.Repeat("%1", 10000), 1)}))
	l, ok := paragraphs(t, d)[0].ListLabel()
	if !ok || len(l.Text) > 1024 {
		t.Errorf("label of %d bytes", len(l.Text))
	}
	if g := table(t, d).Logical(); g.Columns > 16385 {
		t.Errorf("%d columns", g.Columns)
	}
	if err := resolveAll(d); err != nil {
		t.Error(err)
	}
}
