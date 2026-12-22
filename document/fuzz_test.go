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
			_, _ = p.Origin("Alignment")
			for r := range p.Runs() {
				r.Format()
				_, _ = r.Origin("Bold")
			}
			for _, it := range p.Items() {
				it.Drawing()
			}
		}
		var tables func(document.Table)
		tables = func(t document.Table) {
			t.Format()
			for r := range t.Rows() {
				r.Deleted()
			}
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
	if err := readItems(d); err != nil {
		return err
	}
	return d.WriteText(io.Discard)
}

// readItems walks what a document holds beside its blocks.
func readItems(d *document.Document) error {
	fields, err := d.Fields()
	if err != nil {
		return err
	}
	for _, f := range fields {
		f.Code()
		f.Start()
		f.ResultRange()
	}
	bookmarks, err := d.Bookmarks()
	if err != nil {
		return err
	}
	if _, err := d.TextBoxes(); err != nil {
		return err
	}
	d.Styles().Latent()
	for _, b := range bookmarks {
		d.Bookmark(b.Name)
		b.Text()
		b.Range()
	}
	for _, c := range d.Comments() {
		c.Info()
		c.Parent()
		c.Done()
		c.Range()
		c.AnchorText()
	}
	controls, err := d.ContentControls()
	if err != nil {
		return err
	}
	for _, c := range controls {
		c.Type()
		c.Level()
		c.Text()
		c.Items()
		c.Checked()
		c.BoundValue()
	}
	d.Footnotes()
	d.Protection()
	d.Settings()
	_, err = d.Permissions()
	return err
}

func FuzzOpen(f *testing.F) {
	f.Add(`<w:tbl><w:tblPr><w:tblpPr w:tblpX="1"/></w:tblPr><w:tr><w:trPr><w:del w:id="1"/></w:trPr><w:tc><w:p/></w:tc></w:tr></w:tbl>`+
		`<w:p><w:r><w:pict xmlns:v="urn:schemas-microsoft-com:vml"><v:shape id="a"><v:textbox style="mso-next-textbox:#a"><w:txbxContent><w:p/></w:txbxContent></v:textbox></v:shape></w:pict></w:r></w:p>`+
		`<w:sectPr><w:pgBorders><w:top w:val="single"/></w:pgBorders><w:lnNumType w:countBy="5"/><w:docGrid w:charSpace="-1"/></w:sectPr>`,
		`<w:latentStyles w:count="1" w:defQFormat="1"><w:lsdException w:name="a" w:uiPriority="x"/></w:latentStyles>`, "")
	f.Add(`<w:p><w:r><w:t>a</w:t></w:r></w:p>`, styled, listed)
	f.Add(sample+"<w:tr>"+tc(`<w:vMerge/><w:gridSpan w:val="2"/>`, "a")+tc(`<w:hMerge/>`, "b")+"</w:tr></w:tbl>"+item(1, 2), tableStyles, listed)
	f.Add(`<w:p><w:pPr><w:pStyle w:val="Loop"/><w:sectPr><w:headerReference r:id="rIdH"/><w:cols w:num="3" w:equalWidth="0"/></w:sectPr></w:pPr></w:p>`,
		`<w:style w:styleId="Loop"><w:basedOn w:val="Loop"/><w:link w:val="Loop"/></w:style>`,
		`<w:abstractNum w:abstractNumId="0"><w:numStyleLink w:val="N"/></w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>`)
	f.Add(tracked, "", "")
	f.Add(annotated, "", "")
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

const annotated = `<w:p><w:bookmarkStart w:id="1" w:name="a"/><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>IF </w:instrText></w:r>` +
	`<w:fldSimple w:instr="PAGE"/><w:r><w:fldChar w:fldCharType="separate"/></w:r></w:p><w:sdt><w:sdtPr><w:dataBinding w:xpath="/a[0]/@" w:storeItemID="x"/></w:sdtPr>` +
	`<w:sdtContent><w:p><w:commentRangeStart w:id="2"/><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p></w:sdtContent></w:sdt><w:bookmarkEnd w:id="1"/>`

func FuzzParseFieldCode(f *testing.F) {
	f.Add(`HYPERLINK "a\"b" \l x \*MERGEFORMAT`)
	f.Add(`= 1 + "\" \# 0`)
	f.Add(`\`)
	f.Add(`TOC \o "1-3" \`)
	f.Fuzz(func(t *testing.T, instr string) {
		c := document.ParseFieldCode(instr)
		if len(c.Arguments)+len(c.Switches) > len(instr) {
			t.Errorf("%q: %d arguments and %d switches", instr, len(c.Arguments), len(c.Switches))
		}
	})
}
