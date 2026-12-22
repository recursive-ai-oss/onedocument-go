package document_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

// bound returns a document whose body is the given markup, with a data part
// holding data, and the id of that part.
func bound(tb testing.TB, data, body string) *document.Document {
	tb.Helper()
	d := document.New()
	store, err := d.AddCustomXML([]byte(data))
	if err != nil {
		tb.Fatal(err)
	}
	d.Package().MainPart().SetData([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" ` +
		`xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:w15="http://schemas.microsoft.com/office/word/2012/wordml"><w:body>` + strings.ReplaceAll(body, "STORE", store) +
		`</w:body></w:document>`))
	var out bytes.Buffer
	if _, err := d.Package().WriteTo(&out); err != nil {
		tb.Fatal(err)
	}
	if d, err = document.OpenBytes(out.Bytes()); err != nil {
		tb.Fatal(err)
	}
	return d
}

func sdt(tag, kind, path, content string) string {
	return `<w:sdt><w:sdtPr><w:tag w:val="` + tag + `"/><w:id w:val="7"/><w:dataBinding w:xpath="` + path +
		`" w:storeItemID="STORE"/>` + kind + `</w:sdtPr><w:sdtContent>` + content + `</w:sdtContent></w:sdt>`
}

func runOf(s string) string { return `<w:r><w:t>` + s + `</w:t></w:r>` }

func section() string {
	item := `<w:p>` + sdt("name", "<w:text/>", "/order[1]/line[1]/name[1]", runOf("old")) +
		sdt("qty", "<w:text/>", "/order[1]/line[1]/@qty", runOf("0")) + `</w:p>`
	return sdt("lines", "<w15:repeatingSection/>", "/order[1]/line",
		sdt("item", "<w15:repeatingSectionItem/>", "", item))
}

func values(tb testing.TB, d *document.Document) string {
	tb.Helper()
	controls, err := d.ContentControls()
	if err != nil {
		tb.Fatal(err)
	}
	var out []string
	ids := map[int]bool{}
	for _, c := range controls {
		if c.Type() == document.PlainTextControl {
			v, _ := c.BoundValue()
			out = append(out, c.Text()+"="+v)
			if ids[c.ID()] && c.ID() != 7 {
				tb.Error("two controls numbered", c.ID())
			}
			ids[c.ID()] = true
		}
	}
	return strings.Join(out, " ")
}

func TestBindRepeatingSection(t *testing.T) {
	const store = `<order><line qty="1"><name>old</name></line></order>`
	for _, c := range []struct{ data, want string }{
		{`{"line":[{"name":"pen","qty":2},{"name":"ink","qty":5}]}`, "pen=pen 2=2 ink=ink 5=5"},
		{`{"line":[]}`, ""},
		{`{"line":{"name":"nib","qty":1}}`, "nib=nib 1=1"},
	} {
		d := bound(t, store, section())
		report, err := d.BindControls(json.RawMessage(c.data))
		if err != nil || len(report.Defects) != 0 {
			t.Fatal(err, report)
		}
		if got := values(t, d); got != c.want {
			t.Errorf("%s: %q, want %q", c.data, got, c.want)
		}
	}
	d := bound(t, `<order><line qty="3"><name>a</name></line><line qty="4"><name>b</name></line></order>`, section())
	if err := d.RefreshControls(); err != nil {
		t.Fatal(err)
	}
	if got := values(t, d); got != "a=a 3=3 b=b 4=4" {
		t.Errorf("%q", got)
	}
}

func TestBindPictureAndXPath(t *testing.T) {
	shot := func(w int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, 1))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	picture := `<w:p>` + sdt("photo", "<w:picture/>", "/a[1]/photo[1]", `<w:r><w:drawing><a:blip xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"/></w:drawing></w:r>`) + `</w:p>`
	d := bound(t, `<a><photo/></a>`, picture)
	if report, err := d.BindControls(map[string]any{"photo": shot(3)}); err != nil || len(report.Defects) != 0 {
		t.Fatal(err, report)
	}
	controls, _ := d.ContentControls()
	v, status := controls[0].EvaluateBinding()
	if status != document.BindingResolved || !strings.HasPrefix(v, "iVBOR") || d.Package().Part("/word/media/bound1.png") == nil {
		t.Error(status, v)
	}

	d = bound(t, `<a><b n="1">x</b><b n="2">y</b></a>`, `<w:p>`+sdt("second", "<w:text/>", "/a/b[@n='2']", runOf("?"))+`</w:p>`)
	if err := d.RefreshControls(); err != nil {
		t.Fatal(err)
	}
	if got := values(t, d); got != "y=y" {
		t.Errorf("%q", got)
	}
	// Data is not written along a path with a condition.
	report, err := d.BindControls(map[string]any{"b": "z"})
	if err != nil || len(report.Defects) != 1 || report.Defects[0].Code != "binding.unsupported-path" {
		t.Error(err, report)
	}
}

func ExampleDocument_BindControls() {
	d := document.New()
	store, _ := d.AddCustomXML([]byte(`<order><customer/></order>`))
	body, _ := d.Body()
	p, _ := body.AddParagraph("Customer: ")
	c, _ := p.AddContentControl(document.ControlDefinition{Type: document.PlainTextControl,
		Binding: document.Binding{XPath: "/order[1]/customer[1]", StoreItemID: store}}, "name")
	report, err := d.BindControls(map[string]any{"customer": "Ada"})
	value, status := c.EvaluateBinding()
	fmt.Println(c.Text(), value, status, len(report.Defects), err)
	// Output: Ada Ada resolved 0 <nil>
}

func ExampleEvaluateXPath() {
	value, status := document.EvaluateXPath([]byte(`<order><line qty="2">pen</line></order>`), "//line/@qty", nil)
	fmt.Println(value, status)
	// Output: 2 resolved
}

func ExampleDocument_DataStores() {
	d := document.New()
	d.AddCustomXML([]byte(`<order xmlns="urn:example"/>`))
	for _, s := range d.DataStores() {
		fmt.Println(s.RootNamespace, s.Part.Name())
	}
	// Output: urn:example /customXml/item1.xml
}

func ExampleXML() {
	d := document.New()
	store, _ := d.AddCustomXML([]byte(`<order><customer/></order>`))
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	c, _ := p.AddContentControl(document.ControlDefinition{Binding: document.Binding{XPath: "/order[1]/customer[1]",
		StoreItemID: store}}, "name")
	data, _ := document.XML([]byte(`<anything><Customer>Alan</Customer></anything>`))
	d.BindControls(data)
	fmt.Println(c.Text())
	// Output: Alan
}
