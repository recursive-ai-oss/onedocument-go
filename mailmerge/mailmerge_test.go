package mailmerge_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/mailmerge"
)

// withBody returns a document whose body holds the given markup.
func withBody(tb testing.TB, body string) *document.Document {
	tb.Helper()
	d := document.New()
	main := d.Package().MainPart()
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		tb.Fatal(err)
	}
	main.SetData([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:body>` + body + `</w:body></w:document>`))
	var out bytes.Buffer
	if _, err := d.Package().WriteTo(&out); err != nil {
		tb.Fatal(err)
	}
	d, err := document.OpenBytes(out.Bytes())
	if err != nil {
		tb.Fatal(err)
	}
	return d
}

func fld(instr string) string {
	return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">` + instr +
		`</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>old</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
}

func para(content ...string) string { return `<w:p>` + strings.Join(content, "") + `</w:p>` }

func text(s string) string { return `<w:r><w:t xml:space="preserve">` + s + `</w:t></w:r>` }

func texts(tb testing.TB, b []byte) string {
	tb.Helper()
	d, err := document.OpenBytes(b)
	if err != nil {
		tb.Fatal(err)
	}
	body, err := d.Body()
	if err != nil {
		tb.Fatal(err)
	}
	var out []string
	for p := range body.Paragraphs() {
		out = append(out, p.Text())
	}
	return strings.Join(out, "|")
}

type order struct {
	Name  string
	Total float64 `template:"Amount Due"`
}

func TestMerge(t *testing.T) {
	doc := withBody(t, para(text("Dear "), fld("MERGEFIELD Name"), text(":"))+
		para(fld(`MERGEFIELD Amount_Due \# "$#,##0.00" \b "Due: "`))+
		para(fld(`MERGEFIELD Nothing`))+
		para(fld(`IF 1 = 1 "yes" "no"`), text(" "), fld(`MERGEREC \* roman`), text(" "), fld("PAGE")))
	result, err := mailmerge.Merge(doc, []order{{"Ada", 1200}, {"Alan", 0.5}})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range result.Documents {
		got = append(got, texts(t, b))
	}
	want := []string{"Dear Ada:|Due: $1,200.00|yes i old", "Dear Alan:|Due: $0.50|yes ii old"}
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("%q", got)
	}
	if len(result.Defects) != 1 || result.Defects[0].Code != "mailmerge.field-missing" {
		t.Error(result.Defects)
	}

	for mode, want := range map[mailmerge.Mode]int{mailmerge.SingleDocument: 2, mailmerge.Directory: 1} {
		result, err := mailmerge.Merge(doc, json.RawMessage(`[{"Name":"Ada"},{"Name":"Alan"}]`), mailmerge.WithMode(mode))
		if err != nil {
			t.Fatal(err)
		}
		merged, err := document.OpenBytes(result.Documents[0])
		if err != nil {
			t.Fatal(err)
		}
		body, _ := merged.Body()
		if x := string(body.Node().XML()); strings.Count(x, "<w:sectPr") != want-1 || !strings.Contains(x, "Alan") {
			t.Error(mode, x)
		}
	}
}

// A comparison that reads the page number is left to the application, with
// the merge fields in it filled in.
func TestLiveFieldStays(t *testing.T) {
	nested := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">IF </w:instrText></w:r>` +
		fld("PAGE") + `<w:r><w:instrText xml:space="preserve"> = </w:instrText></w:r>` + fld("MERGEFIELD N") +
		`<w:r><w:instrText xml:space="preserve"> "a" "b"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	formula := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">= </w:instrText></w:r>` +
		fld("MERGEFIELD N") + `<w:r><w:instrText xml:space="preserve"> * 3 \# 0.0</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	result, err := mailmerge.Merge(withBody(t, para(nested)+para(formula)), map[string]any{"N": 2})
	if err != nil {
		t.Fatal(err)
	}
	merged, err := document.OpenBytes(result.Documents[0])
	if err != nil {
		t.Fatal(err)
	}
	fields, err := merged.Fields()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fields {
		got = append(got, f.Type()+" "+f.Instruction())
	}
	if len(got) != 2 || !strings.Contains(got[0], "= 2") || got[1] != "PAGE PAGE" {
		t.Errorf("%q", got)
	}
	if s := texts(t, result.Documents[0]); !strings.HasSuffix(s, "|6.0") {
		t.Errorf("%q", s)
	}
}

func TestPictures(t *testing.T) {
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 4, 2))); err != nil {
		t.Fatal(err)
	}
	included := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">INCLUDEPICTURE "</w:instrText></w:r>` +
		fld("MERGEFIELD Photo") + `<w:r><w:instrText xml:space="preserve">"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	result, err := mailmerge.Merge(withBody(t, para(fld("MERGEFIELD Photo"))+para(included)),
		[]map[string]any{{"Photo": img.Bytes()}, {"Photo": img.Bytes()}}, mailmerge.WithMode(mailmerge.SingleDocument))
	if err != nil {
		t.Fatal(err)
	}
	merged, err := document.OpenBytes(result.Documents[0])
	if err != nil {
		t.Fatal(err)
	}
	body, _ := merged.Body()
	x := string(body.Node().XML())
	if strings.Count(x, "<pic:pic") != 4 || strings.Contains(x, "fldChar") || !strings.Contains(x, `cx="38100" cy="19050"`) {
		t.Error(x)
	}
	if len(result.Defects) != 0 {
		t.Error(result.Defects)
	}
}

func TestLimits(t *testing.T) {
	doc := withBody(t, para(fld("MERGEFIELD N")))
	data := []map[string]any{{"N": "a long value"}, {"N": 2}}
	for _, o := range []mailmerge.Option{mailmerge.MaxRecords(1), mailmerge.MaxOutputBytes(10)} {
		if _, err := mailmerge.Merge(doc, data, o); !errors.Is(err, diag.ErrLimit) {
			t.Error(err)
		}
	}
	deep := strings.Repeat(`<w:r><w:fldChar w:fldCharType="begin"/></w:r>`, 40)
	if _, err := mailmerge.Merge(withBody(t, para(deep)), data); !errors.Is(err, diag.ErrLimit) {
		t.Error(err)
	}
	// Variables that hold one another cannot grow without end.
	double := `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">SET a "</w:instrText></w:r>` +
		fld("REF a") + fld("REF a") + `<w:r><w:instrText>xx"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	if _, err := mailmerge.Merge(withBody(t, para(strings.Repeat(double, 40))), data); !errors.Is(err, diag.ErrLimit) {
		t.Error(err)
	}
}

func FuzzMerge(f *testing.F) {
	f.Add(para(fld(`MERGEFIELD N \b "x" \# 0.00 \* Upper`), text("t")))
	f.Add(para(`<w:r><w:fldChar w:fldCharType="begin"/><w:instrText>IF </w:instrText></w:r>`, fld("MERGEFIELD N"),
		`<w:r><w:instrText> &gt; 1 "a`) + para(`b" "c"</w:instrText><w:fldChar w:fldCharType="end"/></w:r>`))
	f.Add(para(fld("NEXT"), fld(`SKIPIF 1 = 1`), fld("SET v 1"), fld("REF v")) + `<w:sectPr/>`)
	f.Add(`<w:p><w:fldSimple w:instr="MERGEFIELD N"><w:r><w:t>x</w:t></w:r></w:fldSimple><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`)
	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 1<<14 {
			return
		}
		d := document.New()
		d.Package().MainPart().SetData([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
			body + `</w:body></w:document>`))
		var out bytes.Buffer
		if _, err := d.Package().WriteTo(&out); err != nil {
			return
		}
		d, err := document.OpenBytes(out.Bytes())
		if err != nil {
			return
		}
		for _, mode := range []mailmerge.Mode{mailmerge.PerRecord, mailmerge.SingleDocument} {
			result, err := mailmerge.Merge(d, []map[string]any{{"N": 2}, {"N": "a b"}}, mailmerge.WithMode(mode),
				mailmerge.MaxOutputBytes(1<<20))
			if err != nil {
				continue
			}
			for _, b := range result.Documents {
				if _, err := document.OpenBytes(b); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}

func TestSelectionAndDirectory(t *testing.T) {
	doc := withBody(t, para(fld("MERGEREC"), text(":"), fld("MERGESEQ"), text(" "), fld("MERGEFIELD N")))
	data := []map[string]any{{"N": "a"}, {"N": "b"}, {"N": "c"}, {"N": "d"}, {"N": "e"}}
	result, err := mailmerge.Merge(doc, data, mailmerge.WithRange(2, 4), mailmerge.WithFilter(func(number int, field func(string) (string, bool)) bool {
		v, _ := field("n")
		return v != "c" && number > 0
	}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, b := range result.Documents {
		got = append(got, texts(t, b))
	}
	if strings.Join(got, ",") != "2:1 b,4:2 d" {
		t.Errorf("%q", got)
	}

	if err := doc.SetMailMergeSettings(document.MailMergeSettings{Type: "catalog"}); err != nil {
		t.Fatal(err)
	}
	result, err = mailmerge.Merge(doc, data[:2], mailmerge.WithMode(mailmerge.SingleDocument))
	if err != nil || len(result.Documents) != 1 {
		t.Fatal(err, result)
	}
	if got := texts(t, result.Documents[0]); got != "1:1 a|2:2 b" {
		t.Errorf("%q", got)
	}
}
