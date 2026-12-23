package redact_test

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/redact"
)

func TestFileWritesNothingUnverified(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "a.docx"), filepath.Join(dir, "b.docx")
	in := document(`<w:p/>`, [2]string{"word/_rels/document.xml.rels", `<Relationships xmlns="` + pkg +
		`/relationships"><Relationship Id="rId2" Type="` + rels + `/customXml" Target="../customXml/item1.xml"/></Relationships>`},
		[2]string{"customXml/item1.xml", `<a><Quillfeather/></a>`})
	if err := os.WriteFile(src, in, 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := redact.RedactFile(src, dst, quill)
	if !errors.Is(err, redact.ErrNotVerified) || report == nil || len(report.Survivors) == 0 {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Error("a file was written")
	}
}

// A region that finds nothing is an error even when the search is skipped.
func TestSkippedSearchStillRefusesAFailedRegion(t *testing.T) {
	plan := redact.Plan{Regions: []redact.Region{redact.Paragraphs{First: 4, Last: 4}}, SkipVerification: true}
	if _, _, err := redact.Redact(document(`<w:p/>`), plan); !errors.Is(err, redact.ErrNotVerified) {
		t.Fatal(err)
	}
	plan = quill
	plan.SkipVerification = true
	_, report, err := redact.Redact(document(`<w:p><w:r><w:t>Quillfeather</w:t></w:r></w:p>`), plan)
	if err != nil || report.Checked || report.Verified {
		t.Fatal(err, report)
	}
}

// Text as a reader sees it, however the file spells it: every one of these is
// removed, and the result holds no piece of it.
func TestRedactAsRead(t *testing.T) {
	r := func(s string) string { return `<w:r><w:t xml:space="preserve">` + s + `</w:t></w:r>` }
	for name, c := range map[string]struct {
		body, literal, piece string
	}{
		"no-break space":  {r("Quill&#160;Feather"), "Quill Feather", "Feather"},
		"soft hyphen":     {r("Quill&#173;feather"), "Quillfeather", "feather"},
		"zero width":      {r("Quill&#8203;feather"), "Quillfeather", "feather"},
		"no-break hyphen": {`<w:r><w:t>123</w:t><w:noBreakHyphen/><w:t>4567</w:t></w:r>`, "123-4567", "4567"},
		"ruby": {`<w:r><w:ruby><w:rt>` + r("kuiru") + `</w:rt><w:rubyBase>` + r("Quill") + `</w:rubyBase></w:ruby></w:r>` +
			`<w:r><w:ruby><w:rt>` + r("feza") + `</w:rt><w:rubyBase>` + r("feather") + `</w:rubyBase></w:ruby></w:r>`, "Quillfeather", "kuiru"},
		"wrapped base64": {`<w:fldData>` + wrapAt(base64.StdEncoding.EncodeToString([]byte("the secret is Quillfeather, kept")), 10) + `</w:fldData>`, "Quillfeather", base64.StdEncoding.EncodeToString([]byte("the secret is Quillfeather, kept"))[20:30]},
		"svg spans":      {`<svg xmlns="http://www.w3.org/2000/svg"><text><tspan>Quill</tspan><tspan>feather</tspan></text></svg>`, "Quillfeather", "feather"},
	} {
		out, _, err := redact.Redact(document(`<w:p>`+c.body+`</w:p>`), redact.Plan{Matches: []redact.Match{{Literal: c.literal}}})
		if err != nil {
			t.Error(name, err)
			continue
		}
		if text := all(t, out); strings.Contains(text, c.piece) {
			t.Error(name, text)
		}
	}
}

func wrapAt(s string, n int) string {
	var b strings.Builder
	for ; len(s) > n; s = s[n:] {
		b.WriteString(s[:n] + "\n")
	}
	return b.String() + s
}

// A PDF inside the file compresses its text; it cannot be called searched.
func TestPDFIsNotVerified(t *testing.T) {
	in := document(`<w:p/>`, [2]string{"word/_rels/document.xml.rels", `<Relationships xmlns="` + pkg +
		`/relationships"><Relationship Id="rId2" Type="` + rels + `/package" Target="embeddings/a.pdf"/></Relationships>`},
		[2]string{"word/embeddings/a.pdf", "%PDF-1.7\n1 0 obj << /Filter /FlateDecode >> stream\n\x78\x9c\x01\x02\nendstream"})
	if _, _, err := redact.Redact(in, quill); !errors.Is(err, redact.ErrNotVerified) {
		t.Fatal(err)
	}
}

// workbook builds a package of one sheet.
func workbook(sheet string, extra ...[2]string) []byte {
	const s = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	const ct = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	return archive(append([][2]string{
		{"[Content_Types].xml", `<Types xmlns="` + pkg + `/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="` + ct + `sheet.main+xml"/>` +
			`<Override PartName="/xl/s.xml" ContentType="` + ct + `worksheet+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="` + ct + `styles+xml"/>` +
			`<Override PartName="/xl/strings.xml" ContentType="` + ct + `sharedStrings+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels + `/worksheet" Target="s.xml"/>` +
			`<Relationship Id="rId2" Type="` + rels + `/styles" Target="styles.xml"/><Relationship Id="rId3" Type="` + rels + `/sharedStrings" Target="strings.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="` + s + `" xmlns:r="` + rels + `"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/styles.xml", `<styleSheet xmlns="` + s + `"><numFmts count="1"><numFmt numFmtId="164" formatCode="000\-00\-0000"/></numFmts>` +
			`<cellXfs count="2"><xf/><xf numFmtId="164" applyNumberFormat="1"/></cellXfs></styleSheet>`},
		{"xl/s.xml", `<worksheet xmlns="` + s + `"><sheetData>` + sheet + `</sheetData></worksheet>`},
	}, extra...))
}

func shared(items string) [2]string {
	return [2]string{"xl/strings.xml", `<sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` + items + `</sst>`}
}

func TestRedactWhatACellShows(t *testing.T) {
	in := workbook(`<row r="1"><c r="A1" s="1"><v>123456789</v></c></row>`, shared(``))
	out, report, err := redact.Redact(in, redact.Plan{Matches: []redact.Match{{Literal: "123-45-6789"}}})
	if err != nil || report.Replacements != 1 {
		t.Fatal(err, report)
	}
	if text := all(t, out); strings.Contains(text, "123456789") {
		t.Error(text)
	}
}

func TestRedactDropsPhoneticReading(t *testing.T) {
	in := workbook(`<row r="1"><c r="A1" t="s"><v>0</v></c></row>`,
		shared(`<si><t>Quillfeather</t><rPh sb="0" eb="12"><t>kuirufeza</t></rPh><phoneticPr fontId="0"/></si>`))
	out, _, err := redact.Redact(in, quill)
	if err != nil {
		t.Fatal(err)
	}
	if text := all(t, out); strings.Contains(text, "kuirufeza") {
		t.Error(text)
	}
}
