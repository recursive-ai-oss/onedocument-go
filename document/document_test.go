package document_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/opc"
)

const (
	w    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	r    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	rels = r + "/"
	ct   = "application/vnd.openxmlformats-officedocument.wordprocessingml."
)

const namespaces = ` xmlns:w="` + w + `" xmlns:r="` + r + `"` +
	` xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"` +
	` xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"` +
	` xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"` +
	` xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape"` +
	` xmlns:v="urn:schemas-microsoft-com:vml" xmlns:x="urn:example:unknown" mc:Ignorable="x"`

// parts builds a document from the content of its parts: "body" is that of
// w:body, and "styles", "numbering", "settings", "header", "footer",
// "footnotes" and "theme" are those of the root elements of their parts.
func parts(t testing.TB, content map[string]string) []byte {
	t.Helper()
	pkg := opc.New()
	main, err := pkg.Add("/word/document.xml", ct+"document.main+xml",
		[]byte("<w:document"+namespaces+"><w:body>"+content["body"]+"</w:body></w:document>"))
	if err != nil {
		t.Fatal(err)
	}
	pkg.Relationships().Add(rels+"officeDocument", main)
	mr, err := main.Relationships()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []struct{ name, root, id string }{{"styles", "styles", ""}, {"numbering", "numbering", ""},
		{"settings", "settings", ""}, {"header", "hdr", "rIdH"}, {"footer", "ftr", "rIdF"}, {"footnotes", "footnotes", ""}, {"comments", "comments", ""}} {
		inner, ok := content[k.name]
		if !ok {
			continue
		}
		p, err := pkg.Add("/word/"+k.name+".xml", ct+k.name+"+xml", []byte("<w:"+k.root+namespaces+">"+inner+"</w:"+k.root+">"))
		if err != nil {
			t.Fatal(err)
		}
		if k.id == "" {
			mr.Add(rels+k.name, p)
		} else {
			mr.Set(opc.Relationship{ID: k.id, Type: rels + k.name, Target: k.name + ".xml"})
		}
	}
	if inner, ok := content["theme"]; ok {
		p, err := pkg.Add("/word/theme/theme1.xml", "application/vnd.openxmlformats-officedocument.theme+xml",
			[]byte(`<a:theme xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main">`+inner+`</a:theme>`))
		if err != nil {
			t.Fatal(err)
		}
		mr.Add(rels+"theme", p)
	}
	var b bytes.Buffer
	if _, err := pkg.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func open(t testing.TB, data []byte) *document.Document {
	t.Helper()
	d, err := document.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func paragraphs(t testing.TB, d *document.Document) []document.Paragraph {
	t.Helper()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	return slices.Collect(body.Paragraphs())
}

func save(t testing.TB, d *document.Document) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func entries(t testing.TB, data []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, f := range z.File {
		rc, err := f.OpenRaw()
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(rc)
		if strings.HasSuffix(f.Name, "document.xml") || f.Name != "" {
			plain, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			text, _ := io.ReadAll(plain)
			m[f.Name] = string(text)
			m["raw:"+f.Name] = string(raw)
		}
	}
	return m
}

func p(text string) string { return "<w:p><w:r><w:t>" + text + "</w:t></w:r></w:p>" }

const styled = `<w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:asciiTheme="minorHAnsi" w:hAnsiTheme="minorHAnsi"/><w:i/><w:sz w:val="22"/></w:rPr></w:rPrDefault>` +
	`<w:pPrDefault><w:pPr><w:spacing w:after="100"/></w:pPr></w:pPrDefault></w:docDefaults>` +
	`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Base"><w:name w:val="Base"/><w:basedOn w:val="Normal"/><w:link w:val="BaseChar"/>` +
	`<w:pPr><w:jc w:val="center"/><w:ind w:left="400" w:hanging="200"/></w:pPr><w:rPr><w:b/><w:caps/><w:color w:val="112233" w:themeColor="accent1" w:themeShade="80"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Child"><w:name w:val="Child"/><w:basedOn w:val="Base"/><w:pPr><w:ind w:firstLine="100"/></w:pPr><w:rPr><w:sz w:val="30"/></w:rPr></w:style>` +
	`<w:style w:type="character" w:styleId="Strong"><w:name w:val="Strong"/><w:rPr><w:b/></w:rPr></w:style>` +
	`<w:style w:type="character" w:styleId="BaseChar"><w:name w:val="Base Char"/><w:rPr><w:smallCaps/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Loop"><w:name w:val="Loop"/><w:basedOn w:val="Loop"/></w:style>`

const themed = `<a:themeElements><a:clrScheme name="t"><a:accent1><a:srgbClr val="FF0000"/></a:accent1></a:clrScheme>` +
	`<a:fontScheme name="f"><a:majorFont><a:latin typeface="Head"/></a:majorFont><a:minorFont><a:latin typeface="Body"/></a:minorFont></a:fontScheme></a:themeElements>`

func TestResolution(t *testing.T) {
	d := open(t, parts(t, map[string]string{"styles": styled, "theme": themed, "body": `` +
		`<w:p><w:pPr><w:pStyle w:val="Child"/></w:pPr>` +
		`<w:r><w:t>a</w:t></w:r>` +
		`<w:r><w:rPr><w:rStyle w:val="Strong"/></w:rPr><w:t>b</w:t></w:r>` +
		`<w:r><w:rPr><w:rStyle w:val="Strong"/><w:b/><w:i w:val="0"/></w:rPr><w:t>c</w:t></w:r>` +
		`<w:r><w:rPr><w:rStyle w:val="Base"/></w:rPr><w:t>linked</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Loop"/></w:pPr></w:p>`}))
	ps := paragraphs(t, d)
	f := ps[0].Format()
	if f.Alignment != document.AlignCenter || f.IndentStart != 400 || f.FirstLineIndent != 100 || f.SpaceAfter != 100 || !f.WidowControl {
		t.Errorf("paragraph format: %+v", f)
	}
	runs := slices.Collect(ps[0].Runs())
	a := runs[0].Format()
	if !a.Bold || !a.Italic || !a.Caps || a.Size != 30 || a.ASCII != "Body" || a.Color != "7F0000" {
		t.Errorf("style chain: %+v", a)
	}
	if runs[1].Format().Bold {
		t.Error("bold in both a paragraph and a character style cancels out")
	}
	if c := runs[2].Format(); !c.Bold || c.Italic {
		t.Errorf("direct formatting wins: %+v", c)
	}
	if l := runs[3].Format(); !l.SmallCaps || l.StyleID != "BaseChar" {
		t.Errorf("linked style: %+v", l)
	}
	ps[1].Format()
	if !slices.ContainsFunc(d.Defects(), func(x diag.Defect) bool { return x.Code == "docx.style-cycle" }) {
		t.Errorf("no cycle defect: %v", d.Defects())
	}
}

func TestEditKeepsWhatItDoesNotKnow(t *testing.T) {
	const planted = `<w:p x:keep="1"><w:pPr><x:ext a="b"/></w:pPr><!-- note --><w:r><w:t>one</w:t><x:inner/></w:r></w:p>` +
		`<x:block><w:p/></x:block><w:p><w:r><w:t>two</w:t></w:r></w:p>`
	data := parts(t, map[string]string{"body": planted, "styles": styled})
	before := entries(t, data)

	d := open(t, data)
	paragraphs(t, d)[0].Format()
	if after := entries(t, save(t, d)); !mapsEqual(before, after) {
		t.Error("reading changed the file")
	}

	ps := paragraphs(t, d)
	if len(ps) != 2 {
		t.Fatalf("an ignorable block is not read: %d paragraphs", len(ps))
	}
	run := slices.Collect(ps[1].Runs())[0]
	if run.Format().Bold {
		t.Fatal("bold before the edit")
	}
	if err := run.SetFormat(document.RunProperties{Bold: document.Set(true), Size: document.Set(document.HalfPoints(28))}); err != nil {
		t.Fatal(err)
	}
	if got := run.Format(); !got.Bold || got.Size != 28 {
		t.Errorf("the cache was not dropped: %+v", got)
	}
	if err := ps[0].SetFormat(document.ParagraphProperties{Alignment: document.Set(document.AlignEnd), KeepNext: document.Set(true)}); err != nil {
		t.Fatal(err)
	}
	after := entries(t, save(t, d))
	main := after["word/document.xml"]
	for _, want := range []string{`<w:p x:keep="1"><w:pPr><w:keepNext/><w:jc w:val="right"/><x:ext a="b"/></w:pPr><!-- note --><w:r><w:t>one</w:t><x:inner/></w:r></w:p>`,
		`<x:block><w:p/></x:block>`, `<w:rPr><w:b/><w:sz w:val="28"/></w:rPr><w:t>two</w:t>`} {
		if !strings.Contains(main, want) {
			t.Errorf("missing %s in %s", want, main)
		}
	}
	for name, v := range before {
		if strings.HasPrefix(name, "raw:") && name != "raw:word/document.xml" && after[name] != v {
			t.Errorf("%s changed", name)
		}
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

const listed = `<w:abstractNum w:abstractNumId="0">` +
	`<w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="upperRoman"/><w:lvlText w:val="%1."/><w:pPr><w:ind w:left="720" w:hanging="360"/></w:pPr></w:lvl>` +
	`<w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="lowerLetter"/><w:lvlText w:val="%1.%2)"/></w:lvl>` +
	`<w:lvl w:ilvl="2"><w:start w:val="4"/><w:numFmt w:val="decimal"/><w:isLgl/><w:lvlRestart w:val="0"/><w:lvlText w:val="%1.%3"/></w:lvl>` +
	`</w:abstractNum><w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num>` +
	`<w:num w:numId="2"><w:abstractNumId w:val="0"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="7"/></w:lvlOverride></w:num>`

func item(num, level int) string {
	return `<w:p><w:pPr><w:numPr><w:ilvl w:val="` + string(rune('0'+level)) + `"/><w:numId w:val="` + string(rune('0'+num)) + `"/></w:numPr></w:pPr></w:p>`
}

func TestListLabels(t *testing.T) {
	body := item(1, 0) + item(1, 1) + item(1, 2) + item(1, 1) + item(1, 0) + item(1, 1) + item(1, 2) + item(2, 0) + item(1, 0)
	d := open(t, parts(t, map[string]string{"body": body, "numbering": listed}))
	var got []string
	for _, p := range paragraphs(t, d) {
		l, ok := p.ListLabel()
		if !ok {
			t.Fatal("no label")
		}
		got = append(got, l.Text)
	}
	want := []string{"I.", "I.a)", "1.4", "I.b)", "II.", "II.a)", "2.5", "VII.", "VIII."}
	if !slices.Equal(got, want) {
		t.Errorf("labels %q, want %q", got, want)
	}
	if f := paragraphs(t, d)[0].Format(); f.IndentStart != 720 || f.FirstLineIndent != -360 || f.NumID != 1 {
		t.Errorf("level indent: %+v", f)
	}
}

func TestListsAuthored(t *testing.T) {
	d := document.New()
	id, err := d.Numbering().AddList(document.NumberedList())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := d.Body()
	var ps []document.Paragraph
	for _, s := range []string{"a", "b", "c"} {
		p, err := body.AddParagraph(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.SetList(id, 0); err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
	again, err := d.Numbering().Restart(id, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := ps[2].SetList(again, 0); err != nil {
		t.Fatal(err)
	}
	ps = paragraphs(t, open(t, save(t, d)))
	var got []string
	for _, p := range ps {
		l, _ := p.ListLabel()
		got = append(got, l.Text)
	}
	if !slices.Equal(got, []string{"1.", "2.", "1."}) || ps[0].Format().IndentStart != 720 {
		t.Errorf("labels %q, format %+v", got, ps[0].Format())
	}
}

const tableStyles = `<w:style w:type="table" w:styleId="T"><w:name w:val="T"/><w:rPr><w:sz w:val="18"/></w:rPr>` +
	`<w:tblPr><w:tblBorders><w:top w:val="single" w:sz="8"/><w:insideH w:val="dotted"/></w:tblBorders></w:tblPr>` +
	`<w:tblStylePr w:type="firstRow"><w:rPr><w:b/></w:rPr><w:tcPr><w:shd w:val="clear" w:fill="111111"/></w:tcPr></w:tblStylePr>` +
	`<w:tblStylePr w:type="band1Horz"><w:tcPr><w:shd w:val="clear" w:fill="222222"/></w:tcPr></w:tblStylePr></w:style>`

func tc(props, text string) string {
	return "<w:tc><w:tcPr>" + props + "</w:tcPr>" + p(text) + "</w:tc>"
}

const sample = `<w:tbl><w:tblPr><w:tblStyle w:val="T"/><w:tblLook w:val="04A0"/></w:tblPr><w:tblGrid><w:gridCol w:w="100"/><w:gridCol w:w="200"/><w:gridCol w:w="300"/></w:tblGrid>`

func table(t *testing.T, d *document.Document) document.Table {
	t.Helper()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for tbl := range body.Tables() {
		return tbl
	}
	t.Fatal("no table")
	return document.Table{}
}

// layout draws the logical cells as "text@row,column rowsxcolumns".
func layout(tbl document.Table) string {
	var out []string
	for c := range tbl.Logical().Cells() {
		out = append(out, c.Text()+"@"+string([]byte{byte('0' + c.Row), ',', byte('0' + c.Column), ' ', byte('0' + c.Rows), 'x', byte('0' + c.Columns)}))
	}
	return strings.Join(out, "; ")
}

func TestTable(t *testing.T) {
	body := sample +
		"<w:tr>" + tc(`<w:vMerge w:val="restart"/>`, "a") + tc(`<w:gridSpan w:val="2"/>`, "b") + "</w:tr>" +
		"<w:tr>" + tc(`<w:vMerge/>`, "") + tc("", "c") + tc("", "d") + "</w:tr>" +
		"<w:tr>" + tc("", "e") + tc("", "f") + tc("", "g") + "</w:tr></w:tbl>"
	data := parts(t, map[string]string{"body": body, "styles": tableStyles})
	d := open(t, data)
	tbl := table(t, d)
	if got, want := layout(tbl), "a@0,0 2x1; b@0,1 1x2; c@1,1 1x1; d@1,2 1x1; e@2,0 1x1; f@2,1 1x1; g@2,2 1x1"; got != want {
		t.Errorf("layout %s", got)
	}
	head, _ := tbl.Cell(0, 1)
	if f := head.Format(); f.Fill != "111111" || f.BorderTop.Width != 8 || f.BorderBottom.Style != "dotted" || f.MarginLeft != 0 {
		t.Errorf("header cell %+v", f)
	}
	for q := range head.Paragraphs() {
		if f := slices.Collect(q.Runs())[0].Format(); !f.Bold || f.Size != 18 {
			t.Errorf("header run %+v", f)
		}
	}
	band, _ := tbl.Cell(1, 1)
	plain, _ := tbl.Cell(2, 1)
	if band.Format().Fill != "222222" || plain.Format().Fill != "" || band.Format().BorderTop.Style != "dotted" {
		t.Errorf("banding %q %q", band.Format().Fill, plain.Format().Fill)
	}
	if got := tbl.Format(); got.StyleID != "T" || !got.Look.FirstRow || !got.Look.BandedRows || got.Look.BandedColumns {
		t.Errorf("table %+v", got)
	}
	text, err := d.ExtractText()
	if err != nil || text != "a\tb\n\tc\td\ne\tf\tg\n" {
		t.Errorf("text %q %v", text, err)
	}
}

func TestTableEdits(t *testing.T) {
	body := sample +
		"<w:tr>" + tc(`<w:vMerge w:val="restart"/>`, "a") + tc(`<w:gridSpan w:val="2"/>`, "b") + "</w:tr>" +
		"<w:tr>" + tc(`<w:vMerge/>`, "") + tc("", "c") + tc("", "d") + "</w:tr></w:tbl>"
	d := open(t, parts(t, map[string]string{"body": body, "styles": tableStyles}))
	tbl := table(t, d)
	step := func(name string, err error, want string) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := layout(tbl); got != want {
			t.Fatalf("%s: %s", name, got)
		}
	}
	step("row inside a merge", tbl.InsertRow(1), "a@0,0 3x1; b@0,1 1x2; @1,1 1x2; c@2,1 1x1; d@2,2 1x1")
	step("delete it", tbl.DeleteRow(1), "a@0,0 2x1; b@0,1 1x2; c@1,1 1x1; d@1,2 1x1")
	step("column through a span", tbl.InsertColumn(2), "a@0,0 2x1; b@0,1 1x3; c@1,1 1x1; @1,2 1x1; d@1,3 1x1")
	step("delete it", tbl.DeleteColumn(2), "a@0,0 2x1; b@0,1 1x2; c@1,1 1x1; d@1,2 1x1")
	step("delete the first row", tbl.DeleteRow(0), "@0,0 1x1; c@0,1 1x1; d@0,2 1x1")
	step("append a row", tbl.InsertRow(1), "@0,0 1x1; c@0,1 1x1; d@0,2 1x1; @1,0 1x1; @1,1 1x1; @1,2 1x1")
	step("merge", tbl.Merge(0, 1, 2, 2), "@0,0 1x1; c\nd@0,1 2x2; @1,0 1x1")
	if len(tbl.Grid()) != 3 {
		t.Errorf("grid %v", tbl.Grid())
	}
	if err := tbl.Merge(1, 0, 1, 2); err == nil {
		t.Error("a merge through a merged cell was accepted")
	}
	for _, size := range [][2]int{{0, 1}, {1, 0}, {-1, 1}, {4, 1}, {1, 4}, {1, math.MaxInt}} {
		if err := tbl.Merge(0, 0, size[0], size[1]); !errors.Is(err, diag.ErrInvalid) {
			t.Errorf("a block of %v: %v", size, err)
		}
	}
}

func TestSectionsAndStories(t *testing.T) {
	body := `<w:p><w:pPr><w:sectPr><w:headerReference w:type="default" r:id="rIdH"/><w:pgSz w:w="15840" w:h="12240" w:orient="landscape"/><w:titlePg/></w:sectPr></w:pPr><w:r><w:t>first</w:t></w:r></w:p>` +
		p("second") + `<w:sectPr><w:footerReference w:type="default" r:id="rIdF"/></w:sectPr>`
	d := open(t, parts(t, map[string]string{"body": body, "header": p("head"), "footer": p("foot"),
		"footnotes": `<w:footnote w:type="separator" w:id="-1"><w:p/></w:footnote><w:footnote w:id="1">` + p("noted") + `</w:footnote>`}))
	sections, err := d.Sections()
	if err != nil || len(sections) != 2 {
		t.Fatal(len(sections), err)
	}
	if s := sections[0].Setup(); !s.Landscape || s.Width != 15840 || !s.TitlePage {
		t.Errorf("setup %+v", s)
	}
	if h, ok := sections[1].Header(document.DefaultHeader); !ok || h.Text() != "head" {
		t.Error("the header is not inherited")
	}
	if _, ok := sections[1].OwnHeader(document.DefaultHeader); ok {
		t.Error("the section has no header of its own")
	}
	if _, ok := sections[1].Header(document.FirstHeader); ok {
		t.Error("there is no fall back between types")
	}
	if sections[0].PageType(true, 1) != document.FirstHeader || sections[0].PageType(false, 2) != document.DefaultHeader {
		t.Error("page types")
	}
	text, err := d.ExtractText()
	if err != nil || text != "first\nsecond\n\nhead\n\nfoot\n\nnoted\n" {
		t.Errorf("text %q %v", text, err)
	}
	if _, err := sections[1].AddHeader(document.EvenHeader); err != nil {
		t.Fatal(err)
	}
}

func TestContent(t *testing.T) {
	body := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> PAGE </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
		`<w:r><w:t>7</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>` +
		`<w:del><w:r><w:delText>gone</w:delText></w:r></w:del><w:ins><w:r><w:t xml:space="preserve"> new </w:t></w:r></w:ins>` +
		`<w:sdt><w:sdtPr/><w:sdtContent><w:r><w:t>in</w:t><w:tab/><w:br/><w:noBreakHyphen/></w:r></w:sdtContent></w:sdt></w:p>` +
		`<w:p><w:pPr><w:rPr><w:del w:id="1"/></w:rPr></w:pPr><w:r><w:t>joined </w:t></w:r></w:p>` + p("here") +
		`<w:p><w:r><mc:AlternateContent><mc:Choice Requires="wps"><w:drawing><wp:anchor behindDoc="1" relativeHeight="5"><wp:positionH relativeFrom="page"><wp:posOffset>100</wp:posOffset></wp:positionH>` +
		`<wp:extent cx="200" cy="300"/><wp:wrapSquare wrapText="bothSides"/><wp:docPr id="3" name="Box" descr="alt"/><a:graphic><a:graphicData><wps:wsp><wps:txbx><w:txbxContent>` + p("boxed") +
		`</w:txbxContent></wps:txbx></wps:wsp></a:graphicData></a:graphic></wp:anchor></w:drawing></mc:Choice><mc:Fallback><w:pict><v:shape><v:textbox><w:txbxContent>` + p("boxed") +
		`</w:txbxContent></v:textbox></v:shape></w:pict></mc:Fallback></mc:AlternateContent></w:r></w:p>`
	d := open(t, parts(t, map[string]string{"body": body}))
	ps := paragraphs(t, d)
	if len(ps) != 4 {
		t.Fatalf("%d paragraphs", len(ps))
	}
	if got := ps[0].Text(); got != "7 new in\t\n-" {
		t.Errorf("text %q", got)
	}
	var drawing document.Drawing
	for _, it := range ps[3].Items() {
		if g, ok := it.Drawing(); ok {
			drawing = g
		}
	}
	if !drawing.Floating || !drawing.BehindText || drawing.Width != 200 || drawing.Horizontal.Offset != 100 ||
		drawing.Wrap != document.WrapSquare || drawing.Description != "alt" || drawing.ZOrder != 5 {
		t.Errorf("drawing %+v", drawing)
	}
	boxes := slices.Collect(ps[3].TextBoxes())
	if len(boxes) != 1 || boxes[0].Text() != "boxed" {
		t.Fatalf("%d boxes", len(boxes))
	}
	text, err := d.ExtractText()
	if err != nil || text != "7 new in\t\n-\njoined here\n\nboxed\n" {
		t.Errorf("text %q %v", text, err)
	}
	q, _ := boxes[0].Paragraph(0)
	if err := q.SetText("changed"); err != nil {
		t.Fatal(err)
	}
	main := entries(t, save(t, d))["word/document.xml"]
	if strings.Count(main, ">changed<") != 2 || strings.Contains(main, ">boxed<") {
		t.Errorf("both copies of the box change: %s", main)
	}
	if d.Compare(document.Position{Paragraph: ps[0]}, document.Position{Paragraph: q}) >= 0 ||
		d.Compare(document.Position{Paragraph: ps[0], Offset: 2}, document.Position{Paragraph: ps[0], Offset: 1}) <= 0 {
		t.Error("position order")
	}
}

func TestAuthoring(t *testing.T) {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	first, err := body.AddParagraph("Title line")
	must(err)
	_, err = d.Styles().AddBuiltIn("Heading 1")
	must(err)
	must(first.SetStyle("heading 1"))
	q, err := body.AddParagraph("see ")
	must(err)
	_, err = q.AddHyperlink("here", "https://example.com/")
	must(err)
	_, err = q.AddPicture(document.Picture{Data: []byte("GIF89a\x02\x00\x01\x00\x00\x00\x00"), Description: "dot"})
	must(err)
	_, err = body.AddTable([][]string{{"a", "b"}, {"c"}})
	must(err)
	sections, err := d.Sections()
	must(err)
	h, err := sections[0].AddHeader(document.DefaultHeader)
	must(err)
	hp, _ := h.Paragraph(0)
	must(hp.SetText("top"))
	must(sections[0].SetPageSize(16838, 11906))
	must(first.EndSection())
	must(d.SetEvenAndOddHeaders(true))
	must(d.SetFormat(format.DOTX))

	d = open(t, save(t, d))
	if d.Format() != format.DOTX || !d.EvenAndOddHeaders() || len(d.Defects()) != 0 {
		t.Errorf("format %v defects %v", d.Format(), d.Defects())
	}
	ps := paragraphs(t, d)
	if f := ps[0].Format(); f.StyleID != "Heading1" || f.OutlineLevel != 0 || !f.KeepNext {
		t.Errorf("heading %+v", f)
	}
	link := slices.Collect(ps[1].Runs())[1]
	if h, ok := link.Hyperlink(); !ok || h.URL != "https://example.com/" || link.Format().Underline != "single" {
		t.Errorf("link %+v %v", h, ok)
	}
	var picture document.Drawing
	for _, it := range ps[1].Items() {
		if g, ok := it.Drawing(); ok {
			picture = g
		}
	}
	if picture.Image() == nil || picture.Width != 2*9525 || picture.Height != 9525 {
		t.Errorf("picture %+v", picture)
	}
	sections, err = d.Sections()
	must(err)
	if len(sections) != 2 || !sections[1].Setup().Landscape {
		t.Fatalf("sections %d", len(sections))
	}
	text, err := d.ExtractText()
	must(err)
	if text != "Title line\nsee here\na\tb\nc\t\n\ntop\n" {
		t.Errorf("text %q", text)
	}
}

func TestLazyAndErrors(t *testing.T) {
	data := parts(t, map[string]string{"body": "<w:p>"})
	d := open(t, data)
	if !mapsEqual(entries(t, data), entries(t, save(t, d))) {
		t.Error("an unparsed main part must be copied as it is")
	}
	if _, err := d.Body(); err == nil {
		t.Error("damaged main part accepted")
	}
	pkg := opc.New()
	empty, _ := pkg.Add("/word/document.xml", ct+"document.main+xml", []byte(`<w:document xmlns:w="`+w+`"/>`))
	pkg.Relationships().Add(rels+"officeDocument", empty)
	var bare bytes.Buffer
	pkg.WriteTo(&bare)
	d = open(t, bare.Bytes())
	if _, err := d.Body(); err != nil || !mapsEqual(entries(t, bare.Bytes()), entries(t, save(t, d))) {
		t.Errorf("reading a document without a body changed it: %v", err)
	}
	pkg = opc.New()
	part, _ := pkg.Add("/xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml", []byte("<a/>"))
	pkg.Relationships().Add(rels+"officeDocument", part)
	var b bytes.Buffer
	pkg.WriteTo(&b)
	if _, err := document.OpenBytes(b.Bytes()); err == nil {
		t.Error("a workbook opened as a document")
	}
}

// Without a numbering part Word numbers a paragraph that names a list; with one
// that lacks the list, the paragraph has no number.
func TestListWithoutNumberingPart(t *testing.T) {
	body := item(7, 0) + item(7, 0) + item(7, 1) + `<w:p/>`
	d := open(t, parts(t, map[string]string{"body": body}))
	var got []string
	for _, p := range paragraphs(t, d) {
		l, _ := p.ListLabel()
		got = append(got, l.Text)
	}
	if want := []string{"1.", "2.", "", ""}; !slices.Equal(got, want) {
		t.Errorf("labels %q, want %q", got, want)
	}
	if f := paragraphs(t, d)[0].Format(); f.IndentStart != 720 || f.FirstLineIndent != -720 {
		t.Errorf("indent: %+v", f)
	}
	d = open(t, parts(t, map[string]string{"body": item(7, 0), "numbering": ``}))
	if l, ok := paragraphs(t, d)[0].ListLabel(); ok {
		t.Errorf("with a numbering part: %q", l.Text)
	}
}

func TestNoParagraphDefaults(t *testing.T) {
	d := open(t, parts(t, map[string]string{"body": `<w:p/><w:p><w:pPr><w:spacing w:line="240" w:after="0"/></w:pPr></w:p>`}))
	ps := paragraphs(t, d)
	if f := ps[0].Format(); f.SpaceAfter != 160 || f.LineSpacing.Value != 278 || f.LineSpacing.Rule != document.LineMultiple {
		t.Errorf("by default: after %v, line %+v", f.SpaceAfter, f.LineSpacing)
	}
	if f := ps[1].Format(); f.SpaceAfter != 0 || f.LineSpacing.Value != 240 {
		t.Errorf("stated: after %v, line %+v", f.SpaceAfter, f.LineSpacing)
	}
}
