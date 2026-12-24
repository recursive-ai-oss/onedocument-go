package onedocument_test

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"regexp"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/html/htmldoc"
	"recursiveai.org/go/onedocument/markdown/mddoc"
)

// pictureFile is a document with the body given, in which {id} is the
// relationship of a stored picture.
func pictureFile(t *testing.T, body string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 4))
	for x := range 8 {
		img.Set(x, 1, color.RGBA{255, 0, 0, 255})
	}
	var data, file bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	d := document.New()
	body0, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	p, err := body0.AddParagraph("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddPicture(document.Picture{Data: data.Bytes()}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(file.Bytes()), int64(file.Len()))
	if err != nil {
		t.Fatal(err)
	}
	id := ""
	for _, f := range r.File {
		if f.Name == "word/_rels/document.xml.rels" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			rels, _ := io.ReadAll(rc)
			for _, m := range regexp.MustCompile(`<Relationship [^>]*>`).FindAllString(string(rels), -1) {
				if strings.Contains(m, `/image"`) {
					id = regexp.MustCompile(`Id="([^"]*)"`).FindStringSubmatch(m)[1]
				}
			}
		}
	}
	if id == "" {
		t.Fatal("no picture relationship")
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
		part.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"` +
			` xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"` +
			` xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><w:body>` +
			strings.ReplaceAll(body, "{id}", id) + `</w:body></w:document>`))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func pict(inner string) string { return `<w:p><w:r><w:pict>` + inner + `</w:pict></w:r></w:p>` }

func picShape(style, attrs, data, more string) string {
	return `<v:shape style="` + style + `"` + attrs + `><v:imagedata ` + data + `/>` + more + `</v:shape>`
}

// written converts and returns the output itself; for ODT its content part.
func written(t *testing.T, data []byte, to format.Format) (string, string) {
	t.Helper()
	var b bytes.Buffer
	f, err := onedocument.OpenBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	loss, err := f.Write(&b, to)
	if err != nil {
		t.Fatal(err)
	}
	if to != format.ODT {
		return b.String(), lossCodes(loss)
	}
	r, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	rc, err := r.Open("content.xml")
	if err != nil {
		t.Fatal(err)
	}
	content, _ := io.ReadAll(rc)
	return string(content), lossCodes(loss)
}

func TestVMLPicturesReachEveryOutput(t *testing.T) {
	const size = "width:100pt;height:50pt"
	plain := picShape(size, ` alt="a &quot;cat&quot;"`, `r:id="{id}" o:title="file"`, "")
	titled := picShape(size, "", `r:id="{id}" o:title="a title"`, "")
	group := `<v:group style="width:200pt;height:100pt" coordsize="2000,1000">` +
		picShape("left:0;top:0;width:1000;height:500", ` alt="one"`, `r:id="{id}"`, "") +
		picShape("left:1000;top:0;width:500;height:500", ` alt="two"`, `r:id="{id}"`, "") + `<v:line/></v:group>`
	both := picShape(size, "", `r:id="{id}"`, `<v:textbox><w:txbxContent><w:p><w:r><w:t>caption</w:t></w:r></w:p></w:txbxContent></v:textbox>`)
	inBox := `<v:shape style="width:200pt;height:100pt"><v:textbox><w:txbxContent>` + pict(plain) + `</w:txbxContent></v:textbox></v:shape>`
	fallback := `<w:p><w:r><mc:AlternateContent xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006">` +
		`<mc:Choice Requires="v"><w:pict>` + plain + `</w:pict></mc:Choice><mc:Fallback><w:pict>` + plain + `</w:pict></mc:Fallback></mc:AlternateContent></w:r></w:p>`
	for _, c := range []struct {
		name, body string
		pictures   int
		// what the HTML holds and the RTF holds
		html, rtf []string
		losses    []string // codes without their format
	}{
		{"inline", pict(plain), 1, []string{`alt="a &#34;cat&#34;"`, `width="133" height="67"`},
			[]string{`\picw8\pich4\picwgoal2000`, `\pichgoal1000`, "wzDescription"}, nil},
		{"title", pict(titled), 1, []string{`alt="a title"`}, []string{"a title"}, nil},
		{"floating and cropped", pict(picShape("position:absolute;"+size, "", `r:id="{id}" cropleft="16384f" cropbottom=".5"`, "")), 1,
			nil, []string{`\piccropl`, `\piccropb`}, []string{"floating"}},
		{"group", pict(group), 2, []string{`alt="one" width="133" height="67"`, `alt="two" width="67" height="67"`},
			[]string{`\picwgoal2000`, `\picwgoal1000`}, []string{"drawings|shape"}},
		{"with a text box", pict(both), 1, []string{"caption"}, []string{"caption"}, nil},
		{"in a text box", pict(inBox), 1, nil, nil, nil},
		{"two branches", fallback, 1, nil, nil, nil},
		{"object", `<w:p><w:r><w:object>` + plain + `<o:OLEObject Type="Embed" ProgID="x"/></w:object></w:r></w:p>`, 1, nil, nil,
			[]string{"ole-objects"}},
		{"no size", pict(picShape("", "", `r:id="{id}"`, "")), 1, []string{`width="8" height="4"`}, []string{`\picwgoal120`}, nil},
	} {
		data := pictureFile(t, c.body)
		for _, to := range []struct {
			format  format.Format
			picture string
			want    []string
			prefix  string
		}{
			{format.HTML, "<img ", c.html, "html."},
			{format.Markdown, "](media/", nil, "markdown."},
			{format.RTF, `\pict` + "{", nil, "rtf."},
			{format.ODT, "<draw:image ", nil, "odt."},
		} {
			out, losses := written(t, data, to.format)
			if to.format == format.RTF {
				to.picture, to.want = `\pngblip`, c.rtf
			}
			if n := strings.Count(out, to.picture); n != c.pictures {
				t.Errorf("%s as %v: %d pictures, want %d (%s)", c.name, to.format, n, c.pictures, losses)
			}
			for _, w := range to.want {
				if !strings.Contains(out, w) {
					t.Errorf("%s as %v: no %q", c.name, to.format, w)
				}
			}
			if to.format == format.ODT {
				continue
			}
			for _, code := range c.losses {
				if !regexp.MustCompile(regexp.QuoteMeta(to.prefix) + "[a-z-]*(" + code + ")").MatchString(losses) {
					t.Errorf("%s as %v: no %s loss in %q", c.name, to.format, code, losses)
				}
			}
			if strings.Contains(losses, to.prefix+"drawings") && c.name != "group" || strings.Contains(losses, "rtf.shape ") && c.name != "group" && c.name != "in a text box" {
				t.Errorf("%s as %v: unexpected loss in %q", c.name, to.format, losses)
			}
		}
	}
}

func TestVMLPicturesThatCannotBeWritten(t *testing.T) {
	for _, c := range []struct{ name, data, html, rtf string }{
		{"linked by address", `o:href="http://example.com/a.png"`, "html.external-image", "rtf.picture"},
		{"linked by relationship", `r:href="rId99"`, "html.external-image", "rtf.picture"},
		{"missing", `r:id="rId99"`, "html.drawings", "rtf.picture"},
	} {
		data := pictureFile(t, pict(picShape("width:10pt;height:10pt", ` alt="gone"`, c.data, "")))
		out, losses := written(t, data, format.HTML)
		if strings.Contains(out, "<img") || strings.Contains(out, "example.com") || !strings.Contains(out, "gone") || !strings.Contains(losses, c.html) {
			t.Errorf("%s: %q %q", c.name, out, losses)
		}
		out, losses = written(t, data, format.RTF)
		if strings.Contains(out, `\pict`+"{") || strings.Contains(out, "example.com") || !strings.Contains(losses, c.rtf) {
			t.Errorf("%s: %q", c.name, losses)
		}
	}
}

func TestVMLPicturesOfPages(t *testing.T) {
	shape := picShape("left:0;top:0;width:1000;height:1000", "", `r:id="{id}"`, "")
	for _, place := range []string{"", "position:absolute;"} {
		body := pict(`<v:group style="` + place + `width:200pt;height:100pt" coordsize="2000,1000">` + shape + `</v:group>`)
		out, losses := written(t, pictureFile(t, body), format.PDF)
		if !strings.Contains(out, "/Image") {
			t.Errorf("%q: the picture of the group is not on the page: %q", place, losses)
		}
	}
}

func TestPictureInHeaderIsReported(t *testing.T) {
	d := document.New()
	main, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := main.AddParagraph("body"); err != nil {
		t.Fatal(err)
	}
	sections, err := d.Sections()
	if err != nil {
		t.Fatal(err)
	}
	header, err := sections[0].AddHeader(document.DefaultHeader)
	if err != nil {
		t.Fatal(err)
	}
	p, err := header.AddParagraph("")
	if err != nil {
		t.Fatal(err)
	}
	var data, file bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	if _, err := p.AddPicture(document.Picture{Data: data.Bytes()}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WriteTo(&file); err != nil {
		t.Fatal(err)
	}
	for _, to := range []format.Format{format.HTML, format.Markdown} {
		if _, losses := written(t, file.Bytes(), to); !strings.Contains(losses, "headers-footers") {
			t.Errorf("%v: %q", to, losses)
		}
	}
}

func TestTablesNestedTooDeeplyAreReported(t *testing.T) {
	html := strings.Repeat("<table><tr><td>", 40) + "leaf" + strings.Repeat("</td></tr></table>", 40)
	for name, c := range map[string]struct{ input, code string }{
		"page.html":     {"<!DOCTYPE html>" + html, "html.depth"},
		"page.markdown": {"text\n\n" + html + "\n", "markdown.depth"},
	} {
		var losses string
		if strings.HasSuffix(name, "html") {
			_, r, err := htmldoc.ReadBytes([]byte(c.input))
			if err != nil {
				t.Fatal(err)
			}
			losses = lossCodes(r)
		} else {
			_, r, err := mddoc.ReadBytes([]byte(c.input))
			if err != nil {
				t.Fatal(err)
			}
			losses = lossCodes(r)
		}
		if !strings.Contains(losses, c.code) {
			t.Errorf("%s: no %s in %q", name, c.code, losses)
		}
	}
}
