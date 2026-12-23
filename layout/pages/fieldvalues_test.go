package pages_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/layout/pages"
)

// A page of 500 points square.
const large = `<w:sectPr><w:pgSz w:w="10000" w:h="10000"/><w:pgMar w:top="720" w:right="0" w:bottom="0" w:left="0"/></w:sectPr>`

func lines(r *pages.Result) (header, body []string) {
	for _, p := range r.Pages {
		var h, b []string
		for _, l := range p.Header {
			h = append(h, l.Text)
		}
		for _, l := range p.Body {
			b = append(b, l.Text)
		}
		header, body = append(header, strings.Join(h, "|")), append(body, strings.Join(b, "|"))
	}
	return header, body
}

func simple(instr, stored string) string {
	return `<w:fldSimple w:instr='` + instr + `'><w:r><w:t>` + stored + `</w:t></w:r></w:fldSimple>`
}

// A running header names the chapter of its page without being asked.
func TestStyleRefHeader(t *testing.T) {
	chapter := func(text, props string) string { return para(text, `<w:pStyle w:val="Heading1"/>`+props) }
	next := `<w:pageBreakBefore/>`
	d := doc(t, chapter("Alpha", "")+para("one", "")+chapter("Beta", "")+para("two", next)+chapter("Gamma", next)+large)
	if _, err := d.Styles().AddBuiltIn("heading 1"); err != nil {
		t.Fatal(err)
	}
	sections, err := d.Sections()
	if err != nil {
		t.Fatal(err)
	}
	h, err := sections[0].AddHeader(document.DefaultHeader)
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.AddParagraph("")
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{`STYLEREF "heading 1"`, `STYLEREF 1 \l`} {
		if _, err := p.AddField(code, "stale"); err != nil {
			t.Fatal(err)
		}
	}
	r, err := pages.Layout(d, pages.WithFonts(fonts(t)))
	if err != nil {
		t.Fatal(err)
	}
	header, _ := lines(r)
	if want := []string{"|AlphaBeta", "|BetaBeta", "|GammaGamma"}; !slices.Equal(header, want) {
		t.Errorf("headers %q, want %q", header, want)
	}
}

// Cross-references and sequences are computed without being asked; other
// fields keep what they store until they are.
func TestFieldsByDefault(t *testing.T) {
	body := `<w:p><w:bookmarkStart w:id="1" w:name="cap"/><w:r><w:t xml:space="preserve">Table </w:t></w:r>` + simple("SEQ t", "7") + `<w:bookmarkEnd w:id="1"/></w:p>` +
		`<w:p>` + simple("REF cap", "old") + `</w:p>` +
		`<w:p><w:pPr><w:pageBreakBefore/></w:pPr>` + simple("PAGEREF cap", "9") + `</w:p>` +
		`<w:p>` + simple("DATE", "then") + `</w:p>` +
		`<w:p>` + simple(`QUOTE "new"`, "old") + `</w:p>` +
		`<w:p>` + complexField("SYMBOL 65", "") + `</w:p>` +
		// IF { PAGE } = 2 "second" "other"
		`<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">IF </w:instrText></w:r>` + complexField("PAGE", "1") +
		`<w:r><w:instrText xml:space="preserve"> = 2 "second" "other"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>never</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	now := time.Date(2030, 1, 2, 3, 4, 0, 0, time.UTC)
	for _, c := range []struct {
		opts []pages.Option
		want []string
	}{
		{[]pages.Option{pages.WithTime(now)}, []string{"Table 1|Table 1", "1|then|old|A|never"}},
		{[]pages.Option{pages.WithUpdatedFields()}, []string{"Table 1|Table 1", "1|then|new|A|second"}},
		{[]pages.Option{pages.WithUpdatedFields(), pages.WithTime(now)}, []string{"Table 1|Table 1", "1|1/2/2030|new|A|second"}},
	} {
		r, err := pages.Layout(doc(t, body+large), append([]pages.Option{pages.WithFonts(fonts(t))}, c.opts...)...)
		if err != nil {
			t.Fatal(err)
		}
		if _, got := lines(r); !slices.Equal(got, c.want) {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

// Indexes and tables of authorities are built by the code that updates them,
// with the pages of this layout, and the document is not changed.
func TestListsAtLayout(t *testing.T) {
	field := func(code, stored string) string {
		return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">` + code +
			`</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>` + stored + `</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
	}
	next := `<w:p><w:pPr><w:pageBreakBefore/></w:pPr>`
	body := `<w:p>` + field(`INDEX \e "; "`, "stale") + `</w:p><w:p>` + field(`TOA \e " - "`, "stale") + `</w:p>` +
		next + field(`XE "Pear"`, "") + `</w:p>` + next + field(`XE "Apple"`, "") + field(`TA \l "Smith v. Jones" \c 1`, "") + `</w:p>`
	d := doc(t, body+large)
	r, err := pages.Layout(d, pages.WithFonts(fonts(t)), pages.WithUpdatedFields())
	if err != nil {
		t.Fatal(err)
	}
	_, got := lines(r)
	if want := "Apple; 3|Pear; 2|Smith v. Jones - 3"; got[0] != want {
		t.Errorf("%q, want %q", got[0], want)
	}
	if text, _ := d.ExtractText(); !strings.Contains(text, "stale") {
		t.Error("layout changed the document")
	}
}

// A page number in the code of a field that shows what it stores is still that
// of its page.
func TestPageInCodeOfUnchangedField(t *testing.T) {
	body := `<w:p/><w:p><w:pPr><w:pageBreakBefore/></w:pPr><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve">IF </w:instrText></w:r>` +
		complexField("PAGE", "1") + `<w:r><w:instrText xml:space="preserve"> = 2 "second" "other"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>` +
		`<w:r><w:t>other</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>`
	r, err := pages.Layout(doc(t, body+large), pages.WithFonts(fonts(t)), pages.WithUpdatedFields())
	if err != nil {
		t.Fatal(err)
	}
	if _, got := lines(r); got[1] != "second" {
		t.Errorf("%q", got)
	}
}
