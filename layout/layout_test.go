package layout_test

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout"
)

func fonts(t testing.TB) *layout.Fonts {
	t.Helper()
	f := layout.NewFonts()
	if err := f.Add(testFont("Test")); err != nil {
		t.Fatal(err)
	}
	return f
}

const pt = layout.Point

// Ten-point text in the test font: 5 points a character, 12 a line.
var plain = &layout.Style{Font: "Test"}

func shape(t testing.TB, p layout.Paragraph) *layout.Shaped {
	t.Helper()
	p.Mark = plain
	s, err := fonts(t).Shape(p)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func text(s string) []layout.Span { return []layout.Span{{Text: s, Style: plain}} }

func all(s *layout.Shaped, width layout.Length) []layout.Line {
	var out []layout.Line
	for at := 0; ; {
		l := s.Line(at, width)
		out = append(out, l)
		if l.Last {
			return out
		}
		at = l.Next
	}
}

func texts(lines []layout.Line) []string {
	var out []string
	for _, l := range lines {
		out = append(out, l.Text)
	}
	return out
}

func TestBreaking(t *testing.T) {
	for _, c := range []struct {
		in    string
		width layout.Length
		want  []string
	}{
		{"aaa bbb ccc", 40 * pt, []string{"aaa bbb", "ccc"}},
		{"abcdefghij", 20 * pt, []string{"abcd", "efgh", "ij"}},
		{"aa\u00adbb", 15 * pt, []string{"aa-", "bb"}},
		// The hyphen itself has to fit.
		{"a aa\u00adbb", 20 * pt, []string{"a", "aabb"}},
		{"ab\u2011cd ef", 30 * pt, []string{"ab-cd", "ef"}},
		// Width smaller than a character still moves on.
		{"ab", 0, []string{"a", "b"}},
		{"", 0, []string{""}},
	} {
		if got := texts(all(shape(t, layout.Paragraph{Spans: text(c.in)}), c.width)); !slices.Equal(got, c.want) {
			t.Errorf("%q at %v: %q, want %q", c.in, c.width.Points(), got, c.want)
		}
	}
}

// A line can be broken again at another width, as beside a floating object.
func TestWidthPerLine(t *testing.T) {
	s := shape(t, layout.Paragraph{Spans: text("aa bb cc dd")})
	first := s.Line(0, 10*pt)
	rest := s.Line(first.Next, 100*pt)
	if first.Text != "aa" || rest.Text != "bb cc dd" || !rest.Last {
		t.Fatalf("%q then %q", first.Text, rest.Text)
	}
}

func TestAlignment(t *testing.T) {
	spans := text("aa bb cc dd")
	j := all(shape(t, layout.Paragraph{Spans: spans, Align: layout.AlignJustify}), 50*pt)
	if j[0].Right != 50*pt || j[1].Right != 10*pt {
		t.Errorf("justified: %v, %v", j[0].Right.Points(), j[1].Right.Points())
	}
	r := all(shape(t, layout.Paragraph{Spans: text("\u05d0\u05d1 ab"), RightToLeft: true}), 100*pt)[0]
	if r.Right != 100*pt || r.Words[0].Right != 100*pt || r.Words[1].X >= r.Words[0].X {
		t.Errorf("right to left: %+v", r.Words)
	}
}

func TestTabs(t *testing.T) {
	p := layout.Paragraph{Spans: []layout.Span{{Text: "a"}, {Kind: layout.TabSpan}, {Text: "12.5"}, {Kind: layout.TabSpan}, {Text: "z"}},
		Tabs: []layout.Tab{{Position: 50 * pt, Kind: layout.TabDecimal}}}
	for i := range p.Spans {
		p.Spans[i].Style = plain
	}
	l := all(shape(t, p), 200*pt)[0]
	if got := []layout.Length{l.Words[1].X, l.Words[2].X}; !slices.Equal(got, []layout.Length{40 * pt, 72 * pt}) {
		t.Errorf("tabs at %v", got)
	}
}

// document builds a document from the content of its body.
func doc(t testing.TB, body string) *document.Document {
	t.Helper()
	d := document.New()
	s, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	// Only the content given.
	for c := range s.Node().Elements() {
		if err := c.Remove(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Node().PrependXML(body); err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if _, err := d.WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	d, err = document.OpenBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func para(text, props string) string {
	return `<w:p><w:pPr>` + props + `<w:spacing w:before="0" w:after="0" w:line="240" w:lineRule="auto"/><w:rPr><w:rFonts w:ascii="Test" w:hAnsi="Test"/><w:sz w:val="20"/></w:rPr></w:pPr>` +
		`<w:r><w:rPr><w:rFonts w:ascii="Test" w:hAnsi="Test"/><w:sz w:val="20"/></w:rPr><w:t xml:space="preserve">` + text + `</w:t></w:r></w:p>`
}

func row(props string, cells ...string) string {
	s := `<w:tr><w:trPr>` + props + `</w:trPr>`
	for _, c := range cells {
		s += `<w:tc>` + c + `</w:tc>`
	}
	return s + `</w:tr>`
}

// A page of 100 points square without margins: eight lines.
const square = `<w:sectPr><w:pgSz w:w="2000" w:h="2000"/><w:pgMar w:top="0" w:right="0" w:bottom="0" w:left="0"/></w:sectPr>`

func lay(t testing.TB, body string, opts ...layout.Option) *layout.Result {
	t.Helper()
	r, err := layout.Layout(doc(t, body+square), append([]layout.Option{layout.WithFonts(fonts(t))}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func bodies(r *layout.Result) [][]string {
	var out [][]string
	for _, p := range r.Pages {
		var page []string
		for _, l := range p.Body {
			page = append(page, l.Text)
		}
		out = append(out, page)
	}
	return out
}

func numbered(n int) (string, []string) {
	var body strings.Builder
	var names []string
	for i := range n {
		names = append(names, "p"+strconv.Itoa(i))
		body.WriteString(para(names[i], ""))
	}
	return body.String(), names
}

func TestKeepWithNext(t *testing.T) {
	body, names := numbered(6)
	r := lay(t, body+para("k1", "<w:keepNext/>")+para("k2", "<w:keepNext/>")+para("end", ""))
	want := [][]string{names, {"k1", "k2", "end"}}
	if got := bodies(r); !reflect.DeepEqual(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
}

// A paragraph far longer than a page is broken page by page.
func TestLongParagraph(t *testing.T) {
	words := strings.TrimSpace(strings.Repeat("abcdefghijklmnopqrs ", 100))
	r := lay(t, para(words, ""))
	if len(r.Pages) != 13 {
		t.Fatalf("%d pages", len(r.Pages))
	}
	lines := 0
	for _, p := range r.Pages {
		lines += len(p.Body)
	}
	if lines != 100 {
		t.Errorf("%d lines", lines)
	}
}

func TestTableAcrossPages(t *testing.T) {
	body := "<w:tbl>" + row("<w:tblHeader/>", para("head", ""))
	for i := range 9 {
		body += row("", para("r"+strconv.Itoa(i), ""))
	}
	body += row("<w:del w:id=\"1\" w:author=\"a\"/>", para("gone", "")) + "</w:tbl>"
	r := lay(t, body)
	if len(r.Pages) != 2 {
		t.Fatalf("%d pages", len(r.Pages))
	}
	rows := r.Pages[1].Tables[0].Rows
	if !rows[0].Repeated || rows[0].Index != 0 || rows[1].Index != 8 || rows[1].Y != 12*pt {
		t.Errorf("second page: %+v %+v", *rows[0], *rows[1])
	}
	if h := rows[len(rows)-1].Height; h != 0 {
		t.Errorf("a deleted row is %v tall", h.Points())
	}
}

func TestLimits(t *testing.T) {
	body, _ := numbered(100)
	r := lay(t, body, layout.WithMaxPages(2))
	if len(r.Pages) != 2 || !slices.Contains(r.Notes, "layout.page-limit") {
		t.Errorf("%d pages, notes %q", len(r.Pages), r.Notes)
	}
	nested := para("deep", "")
	for range 30 {
		nested = "<w:tbl>" + row("", nested+para("", "")) + "</w:tbl>"
	}
	if r := lay(t, nested); !slices.Contains(r.Notes, "layout.table-depth") {
		t.Errorf("notes %q", r.Notes)
	}
	_, err := layout.Layout(doc(t, para("x", "")))
	if !errors.Is(err, diag.ErrUnsupported) {
		t.Errorf("without a font: %v", err)
	}
}

// Margins, columns and cells that leave no room still end.
func TestNoRoom(t *testing.T) {
	body := para("some words here", "<w:keepNext/><w:keepLines/>") + "<w:tbl>" + row("<w:tblHeader/>", para("a b c", "")) +
		row("<w:cantSplit/>", para("d e f", "")) + "</w:tbl>" +
		`<w:sectPr><w:pgSz w:w="200" w:h="200"/><w:pgMar w:top="3000" w:right="3000" w:bottom="3000" w:left="3000"/><w:cols w:num="40"/></w:sectPr>`
	r, err := layout.Layout(doc(t, body), layout.WithFonts(fonts(t)), layout.WithMaxPages(50))
	if err != nil || len(r.Pages) == 0 {
		t.Fatal(err)
	}
}

// One document may be laid out by several goroutines, with the same result.
func TestConcurrent(t *testing.T) {
	body, _ := numbered(30)
	d := doc(t, body+"<w:tbl>"+row("", para("cell", ""))+"</w:tbl>"+square)
	f := fonts(t)
	results := make([][][]string, 8)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := layout.Layout(d, layout.WithFonts(f))
			if err != nil {
				t.Error(err)
				return
			}
			results[i] = bodies(r)
		}()
	}
	wg.Wait()
	for _, got := range results[1:] {
		if !reflect.DeepEqual(got, results[0]) {
			t.Fatal("results differ")
		}
	}
}

func FuzzLayout(f *testing.F) {
	f.Add(para("hello world", `<w:jc w:val="both"/><w:bidi/>`))
	f.Add("<w:tbl><w:tblPr><w:tblW w:w=\"99999999\" w:type=\"pct\"/></w:tblPr>" + row("<w:tblHeader/>", para("a", "")) +
		row(`<w:trHeight w:val="2147483647" w:hRule="exact"/>`, para("b", "")) + "</w:tbl>")
	f.Add(para("a", `<w:sectPr><w:type w:val="continuous"/><w:cols w:num="3" w:sep="1"/></w:sectPr>`) + para("b c d", `<w:ind w:left="-99999999" w:hanging="99999999"/>`))
	f.Add(withRun(para("words beside a shape", `<w:framePr w:dropCap="drop" w:lines="999999"/>`), anchored(10, -10, 40, 40, `<wp:wrapSquare wrapText="largest"/>`)))
	f.Add(withRun(para("a", ""), `<w:r><w:pict xmlns:v="urn:schemas-microsoft-com:vml"><v:shape style="position:absolute;margin-left:99999999999in;width:-1pt;height:1e9cm"><v:textpath string="x"/></v:shape></w:pict></w:r>`))
	f.Add(`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> INDEX </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> XE "a:b:c" </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`)
	font := testFont("Test")
	f.Fuzz(func(t *testing.T, body string) {
		d := document.New()
		s, _ := d.Body()
		if _, err := s.Node().PrependXML(body); err != nil {
			return
		}
		fonts := layout.NewFonts()
		if err := fonts.Add(font); err != nil {
			t.Fatal(err)
		}
		layout.Layout(d, layout.WithFonts(fonts), layout.WithMaxPages(20), layout.WithUpdatedFields())
	})
}
