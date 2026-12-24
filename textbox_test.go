package onedocument_test

import (
	"archive/zip"
	"bytes"
	"strconv"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
)

func boxRun(t string) string { return `<w:r><w:t>` + t + `</w:t></w:r>` }

func vmlShape(style, inner string) string {
	return `<v:shape xmlns:v="urn:schemas-microsoft-com:vml" style="` + style + `"><v:textbox><w:txbxContent>` + inner + `</w:txbxContent></v:textbox></v:shape>`
}

func vmlBox(style, inner string) string {
	return `<w:r><w:pict>` + vmlShape(style, inner) + `</w:pict></w:r>`
}

func wpsShape(x int, text string) string {
	return `<wps:wsp><wps:cNvSpPr txBox="1"/><wps:spPr><a:xfrm><a:off x="` + strconv.Itoa(x) + `" y="0"/><a:ext cx="1270000" cy="1270000"/></a:xfrm><a:prstGeom prst="rect"/></wps:spPr><wps:txbx><w:txbxContent>` +
		text + `</w:txbxContent></wps:txbx><wps:bodyPr/></wps:wsp>`
}

func drawingRun(width int, uri, content string) string {
	return `<w:r><w:drawing><wp:inline xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"><wp:extent cx="` + strconv.Itoa(width) + `" cy="1270000"/><wp:docPr id="1" name="b"/>` +
		`<a:graphic xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:graphicData uri="http://schemas.microsoft.com/office/word/2010/` + uri + `" xmlns:wps="http://schemas.microsoft.com/office/word/2010/wordprocessingShape" xmlns:wpg="http://schemas.microsoft.com/office/word/2010/wordprocessingGroup">` +
		content + `</a:graphicData></a:graphic></wp:inline></w:drawing></w:r>`
}

func wpsBox(inner string) string {
	return drawingRun(1270000, "wordprocessingShape", wpsShape(0, inner))
}

// nested is n boxes inside one another; the outermost text is L1 and the
// innermost "leaf".
func nested(box func(string) string, n int) string {
	p := `<w:p>` + boxRun("leaf") + `</w:p>`
	for i := n; i > 0; i-- {
		p = `<w:p>` + boxRun("L"+strconv.Itoa(i)+".") + box(p) + `</w:p>`
	}
	return p
}

// wordFile is a document with the body given.
func wordFile(t *testing.T, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	if _, err := document.New().WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, f := range r.File {
		if f.Name != "word/document.xml" {
			if err := w.Copy(f); err != nil {
				t.Fatal(err)
			}
			continue
		}
		part, err := w.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + `</w:body></w:document>`))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// converted writes a document in a format and returns its text as this
// library reads it back, or the output itself for HTML and Markdown.
func converted(t *testing.T, data []byte, to format.Format) (string, *diag.LossReport) {
	t.Helper()
	f, err := onedocument.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	loss, err := f.Write(&b, to)
	if err != nil {
		t.Fatal(err)
	}
	if to != format.RTF && to != format.ODT {
		return b.String(), loss
	}
	back, err := onedocument.OpenBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	if err := back.WriteText(&text); err != nil {
		t.Fatal(err)
	}
	return text.String(), loss
}

func once(t *testing.T, what, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if n := strings.Count(text, w); n != 1 {
			t.Errorf("%s: %q appears %d times in %q", what, w, n, text)
		}
	}
}

func lossCodes(r *diag.LossReport) string {
	var out []string
	if r != nil {
		for _, l := range r.Losses() {
			out = append(out, l.Code)
		}
	}
	return strings.Join(out, " ")
}

func TestTextBoxesReachEveryOutput(t *testing.T) {
	plain := func(s string) string { return vmlBox("width:100pt;height:100pt", s) }
	floating := func(s string) string {
		return vmlBox("position:absolute;margin-left:20pt;width:100pt;height:100pt", s)
	}
	group := `<w:p><w:r><w:pict><v:group xmlns:v="urn:schemas-microsoft-com:vml" style="width:300pt;height:100pt" coordsize="3000,1000">` +
		vmlShape("left:0;top:0;width:1000;height:1000", `<w:p>`+boxRun("L1.")+`</w:p>`) +
		vmlShape("left:1500;top:0;width:1000;height:1000", `<w:p>`+boxRun("leaf")+`</w:p>`) + `</v:group></w:pict></w:r></w:p>`
	wpg := `<w:p>` + drawingRun(3810000, "wordprocessingGroup", `<wpg:wgp><wpg:grpSpPr><a:xfrm><a:off x="0" y="0"/><a:ext cx="3810000" cy="1270000"/><a:chOff x="0" y="0"/><a:chExt cx="3810000" cy="1270000"/></a:xfrm></wpg:grpSpPr>`+
		wpsShape(0, `<w:p>`+boxRun("L1.")+`</w:p>`)+wpsShape(1905000, `<w:p>`+boxRun("leaf")+`</w:p>`)+`</wpg:wgp>`) + `</w:p>`
	for _, c := range []struct{ name, body string }{
		{"VML", nested(plain, 1)},
		{"VML twice", nested(plain, 2)},
		{"floating VML twice", nested(floating, 2)},
		{"DrawingML twice", nested(wpsBox, 2)},
		{"VML group", group},
		{"DrawingML group", wpg},
	} {
		data := wordFile(t, c.body)
		words := []string{"L1.", "leaf"}
		if strings.HasSuffix(c.name, "twice") {
			words = append(words, "L2.")
		}
		for _, to := range []format.Format{format.HTML, format.Markdown, format.RTF, format.ODT} {
			text, _ := converted(t, data, to)
			once(t, c.name+" as "+to.String(), text, words...)
		}
	}
}

func TestTextBoxLossesOfPages(t *testing.T) {
	plain := func(s string) string { return vmlBox("width:100pt;height:100pt", s) }
	_, loss := converted(t, wordFile(t, nested(plain, 20)), format.PDF)
	if !strings.Contains(lossCodes(loss), "pdf.text-box-depth") {
		t.Errorf("no depth loss in %q", lossCodes(loss))
	}
}

func TestTextBoxesNestedTooDeeply(t *testing.T) {
	plain := func(s string) string { return vmlBox("width:100pt;height:100pt", s) }
	data := wordFile(t, nested(plain, 40))
	for to, code := range map[format.Format]string{format.HTML: "html.text-box-depth", format.Markdown: "markdown.text-box-depth",
		format.RTF: "rtf.text-box-depth", format.ODT: "odt.nesting"} {
		text, loss := converted(t, data, to)
		if !strings.Contains(lossCodes(loss), code) {
			t.Errorf("%v: no %s in %q", to, code, lossCodes(loss))
		}
		once(t, to.String(), text, "L1.", "L16.")
	}
}
