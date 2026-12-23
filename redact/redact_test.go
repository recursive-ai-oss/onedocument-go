package redact_test

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/redact"
)

const (
	w    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	rels = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	pkg  = "http://schemas.openxmlformats.org/package/2006"
)

// document builds a Word package with the body and extra entries.
func document(body string, extra ...[2]string) []byte {
	parts := append([][2]string{
		{"[Content_Types].xml", `<Types xmlns="` + pkg + `/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels +
			`/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="` + w + `"><w:body>` + body + `</w:body></w:document>`},
	}, extra...)
	return archive(parts)
}

func archive(parts [][2]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range parts {
		f, _ := z.Create(p[0])
		io.WriteString(f, p[1])
	}
	z.Close()
	return b.Bytes()
}

func all(t *testing.T, data []byte) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	out := z.Comment
	for _, f := range z.File {
		r, _ := f.Open()
		b, _ := io.ReadAll(r)
		out += f.Name + string(b)
	}
	return out
}

var quill = redact.Plan{Matches: []redact.Match{{Literal: "Quillfeather"}}}

func TestRedactAcrossReadings(t *testing.T) {
	for name, body := range map[string]string{
		"runs":    `<w:p><w:r><w:t>Qu</w:t></w:r><w:r><w:t><![CDATA[ill]]>&#102;eather</w:t></w:r></w:p>`,
		"deleted": `<w:p><w:r><w:t>Quill</w:t></w:r><w:del><w:r><w:delText>feather</w:delText></w:r></w:del></w:p>`,
		"code":    `<w:p><w:r><w:instrText>QUOTE Quill</w:instrText></w:r><w:r><w:t>x</w:t></w:r><w:r><w:instrText>feather</w:instrText></w:r></w:p>`,
		"field":   `<w:p><w:fldSimple w:instr="QUOTE Quillfeather"/></w:p>`,
	} {
		out, report, err := redact.Redact(document(body), quill)
		if err != nil {
			t.Fatal(name, err)
		}
		if text := all(t, out); !report.Verified || strings.Contains(text, "feather") {
			t.Error(name, report.Verified, report.Survivors, text)
		}
	}
}

// A secret in an element name cannot be rewritten, and the file must not be
// called verified.
func TestRedactReportsWhatSurvives(t *testing.T) {
	in := document(`<w:p/>`, [2]string{"word/_rels/document.xml.rels", `<Relationships xmlns="` + pkg +
		`/relationships"><Relationship Id="rId2" Type="` + rels + `/customXml" Target="../customXml/item1.xml"/></Relationships>`},
		[2]string{"customXml/item1.xml", `<a><Quillfeather/></a>`})
	out, _, err := redact.Redact(in, quill)
	if !errors.Is(err, redact.ErrNotVerified) || out != nil {
		t.Fatal(err, len(out))
	}
	plan := quill
	plan.AllowUnverified = true
	out, report, err := redact.Redact(in, plan)
	if err != nil || out == nil {
		t.Fatal(err)
	}
	if report.Verified || len(report.Survivors) == 0 {
		t.Errorf("%+v", report)
	}
	for _, s := range report.Survivors {
		if strings.Contains(s, "Quillfeather") {
			t.Error("the report carries the text:", s)
		}
	}
}

func TestFileNeverWritesOverItsSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.docx")
	in := document(`<w:p><w:r><w:t>Quillfeather</w:t></w:r></w:p>`)
	if err := os.WriteFile(path, in, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := redact.RedactFile(path, path, quill); !errors.Is(err, redact.ErrSamePath) {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, in) {
		t.Error("the source changed")
	}
}

func TestEmptyPlan(t *testing.T) {
	if _, _, err := redact.Redact(document(""), redact.Plan{}); !errors.Is(err, diag.ErrInvalid) {
		t.Fatal(err)
	}
}

// Whatever the runs hold, a file called verified does not show the word.
func FuzzRedact(f *testing.F) {
	f.Add(`<w:r><w:t>Quill</w:t></w:r><w:r><w:t>feather</w:t></w:r>`)
	f.Add(`<w:r><w:t>Qu<!-- c -->ill</w:t><w:tab/><w:t>feather Quillfeather</w:t></w:r>`)
	f.Add(`<w:ins><w:r><w:t>Quill</w:t></w:r></w:ins><w:del><w:r><w:delText>feather</w:delText></w:r></w:del>`)
	f.Add(`<w:r><w:t>%51uillfeather _x0051_uillfeather &#x51;uillfeather</w:t></w:r><w:x a="UXVpbGxmZWF0aGVy"/>`)
	f.Add(`<w:hyperlink w:anchor="Quillfeather"><w:r><w:instrText>REF Quillfeather</w:instrText></w:r></w:hyperlink>`)
	f.Fuzz(func(t *testing.T, content string) {
		if len(content) > 1<<14 {
			t.Skip()
		}
		plan := quill
		plan.Limits = diag.Limits{MaxTotalSize: 1 << 20, MaxPartSize: 1 << 18}
		out, report, err := redact.Redact(document("<w:p>"+content+"</w:p>"), plan)
		if err != nil || !report.Verified {
			return
		}
		if strings.Contains(all(t, out), "Quillfeather") {
			t.Errorf("verified, with the word in the output: %q", content)
		}
	})
}

// A formula that computed the text would compute it again.
func TestRedactDropsFormulaOfAMatchingResult(t *testing.T) {
	const s = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	z.SetComment("Quillfeather")
	for _, p := range [][2]string{
		{"[Content_Types].xml", `<Types xmlns="` + pkg + `/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/s.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="` + s + `" xmlns:r="` + rels + `"><sheets><sheet name="a" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels + `/worksheet" Target="s.xml"/></Relationships>`},
		{"xl/s.xml", `<worksheet xmlns="` + s + `"><sheetData><row r="1"><c r="A1" t="str"><f t="shared" si="0" ref="A1:A2">"Quill"&amp;B1</f><v>Quillfeather</v></c></row>` +
			`<row r="2"><c r="A2" t="str"><f t="shared" si="0"/><v>Quillpen</v></c></row></sheetData></worksheet>`},
	} {
		f, _ := z.Create(p[0])
		io.WriteString(f, p[1])
	}
	z.Close()
	out, report, err := redact.Redact(b.Bytes(), quill)
	if err != nil {
		t.Fatal(err)
	}
	text := all(t, out)
	if !report.Verified || strings.Contains(text, "Quillfeather") || strings.Contains(text, `&amp;B1</f>`) ||
		!strings.Contains(text, `<f>"Quill"&amp;B2</f>`) {
		t.Error(report.Verified, report.Survivors, text)
	}
}
