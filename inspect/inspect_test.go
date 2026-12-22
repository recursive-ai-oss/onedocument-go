package inspect_test

import (
	"archive/zip"
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/inspect"
)

const (
	w    = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	rels = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	pkg  = "http://schemas.openxmlformats.org/package/2006"
	ct   = "application/vnd.openxmlformats-officedocument.wordprocessingml."
)

// document builds a Word package with the body and, when comment is given,
// one comment.
func document(body, comment string) []byte {
	parts := [][2]string{
		{"[Content_Types].xml", `<Types xmlns="` + pkg + `/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="` + ct + `document.main+xml"/>` +
			`<Override PartName="/word/comments.xml" ContentType="` + ct + `comments+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels +
			`/officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="` + w + `"><w:body>` + body + `</w:body></w:document>`},
	}
	if comment != "" {
		parts = append(parts,
			[2]string{"word/_rels/document.xml.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId2" Type="` +
				rels + `/comments" Target="comments.xml"/></Relationships>`},
			[2]string{"word/comments.xml", `<w:comments xmlns:w="` + w + `"><w:comment w:id="0" w:author="Ann"><w:p><w:r><w:t>` +
				comment + `</w:t></w:r></w:p></w:comment></w:comments>`})
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range parts {
		f, _ := z.Create(p[0])
		io.WriteString(f, p[1])
	}
	z.Close()
	return b.Bytes()
}

func commented(text string) []byte {
	return document(`<w:p><w:commentRangeStart w:id="0"/><w:r><w:t>Hello</w:t></w:r><w:commentRangeEnd w:id="0"/>`+
		`<w:r><w:commentReference w:id="0"/></w:r></w:p>`, text)
}

func part(t *testing.T, data []byte, name string) string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open(name)
	if err != nil {
		return ""
	}
	b, _ := io.ReadAll(f)
	return string(b)
}

func TestSanitizeRemovesHiddenTextAndComments(t *testing.T) {
	in := document(`<w:p><w:r><w:t>shown</w:t></w:r><w:r><w:rPr><w:vanish/></w:rPr><w:t>Quillfeather</w:t></w:r>`+
		`<w:r><w:commentReference w:id="0"/></w:r></w:p>`, "Sandpiper")
	out, report, err := inspect.Sanitize(in)
	if err != nil {
		t.Fatal(err)
	}
	body := part(t, out, "word/document.xml")
	if strings.Contains(body, "Quillfeather") || strings.Contains(body, "commentReference") || !strings.Contains(body, "shown") {
		t.Error("body:", body)
	}
	if part(t, out, "word/comments.xml") != "" {
		t.Error("the comments part is still there")
	}
	if !report.Verified || report.Statuses[inspect.HiddenText] != inspect.Removed {
		t.Errorf("%+v", report)
	}
}

func TestSanitizeReportsCopies(t *testing.T) {
	in := document(`<w:p><w:r><w:t>Quillfeather is visible</w:t></w:r></w:p>`+
		`<w:p><w:r><w:rPr><w:vanish/></w:rPr><w:t>Quillfeather</w:t></w:r></w:p>`, "")
	_, report, err := inspect.Sanitize(in)
	if err != nil {
		t.Fatal(err)
	}
	if report.Verified || len(report.Copies) != 1 || report.Copies[0].Category != inspect.HiddenText {
		t.Errorf("verified %v, copies %+v", report.Verified, report.Copies)
	}
}

func TestUnselectedIsLeftByteForByte(t *testing.T) {
	in := commented("Sandpiper")
	out, report, err := inspect.Sanitize(in, inspect.Except(inspect.Comments))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"word/document.xml", "word/comments.xml"} {
		if part(t, out, name) != part(t, in, name) {
			t.Error(name, "changed")
		}
	}
	if report.Statuses[inspect.Comments] != inspect.NotSelected ||
		!slices.ContainsFunc(report.After, func(f inspect.Finding) bool { return f.Category == inspect.Comments }) {
		t.Errorf("%+v", report)
	}
}

func TestCategories(t *testing.T) {
	for _, c := range inspect.Categories() {
		if got, ok := inspect.ParseCategory(string(c)); !ok || got != c {
			t.Error(c)
		}
		if c.ReportOnly() && c.Default() {
			t.Error(c, "is removed by default")
		}
	}
}
