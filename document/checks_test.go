package document_test

import (
	"slices"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/opc"
)

// readAll reads what the checks look at, twice, so that a fault reported more
// than once shows.
func readAll(t *testing.T, d *document.Document) {
	t.Helper()
	for range 2 {
		sections, err := d.Sections()
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range sections {
			s.Setup()
			for b := range s.Blocks() {
				if tbl, ok := b.(document.Table); ok {
					tbl.Logical()
				}
			}
		}
		d.Footnotes()
		for _, c := range d.Comments() {
			c.Range()
		}
		if _, err := d.ExtractText(); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Revisions(); err != nil {
			t.Fatal(err)
		}
	}
}

func codes(d *document.Document) []string {
	var out []string
	for _, x := range d.Defects() {
		out = append(out, x.Code)
	}
	slices.Sort(out)
	return out
}

func TestReadingReportsFaults(t *testing.T) {
	cell := func(props, text string) string {
		return `<w:tc><w:tcPr>` + props + `</w:tcPr><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:tc>`
	}
	table := func(rows ...string) string {
		s := `<w:tbl><w:tblPr/><w:tblGrid><w:gridCol w:w="2000"/><w:gridCol w:w="2000"/></w:tblGrid>`
		for _, r := range rows {
			s += `<w:tr>` + r + `</w:tr>`
		}
		return s + `</w:tbl>`
	}
	ref := func(local, id string) string { return `<w:r><w:` + local + ` w:id="` + id + `"/></w:r>` }
	note := func(local, id string) string {
		return `<w:` + local + ` w:id="` + id + `" w:author="A"><w:p/></w:` + local + `>`
	}
	ins := func(attrs string) string { return `<w:p><w:ins ` + attrs + `><w:r><w:t>a</w:t></w:r></w:ins></w:p>` }
	for _, tc := range []struct {
		name  string
		parts map[string]string
		want  []string
	}{
		{"sound", map[string]string{"body": table(cell(`<w:vMerge w:val="restart"/>`, "a")+cell("", "b"), cell(`<w:vMerge/>`, "")+cell("", "c")) +
			`<w:p><w:commentRangeStart w:id="0"/><w:commentRangeEnd w:id="0"/>` + ref("commentReference", "0") + ref("footnoteReference", "1") + `</w:p>` +
			ins(`w:id="9" w:author="A" w:date="2020-01-02T03:04:05Z"`),
			"comments": note("comment", "0"), "footnotes": note("footnote", "1")}, nil},
		{"missing note", map[string]string{"body": `<w:p>` + ref("footnoteReference", "7") + `</w:p>`}, []string{"docx.note-missing"}},
		{"two notes of one id", map[string]string{"body": `<w:p/>`, "footnotes": note("footnote", "1") + note("footnote", "1")},
			[]string{"docx.note-duplicate-id"}},
		{"two comments of one id", map[string]string{"body": `<w:p/>`, "comments": note("comment", "0") + note("comment", "0")},
			[]string{"docx.comment-duplicate-id"}},
		{"missing comment", map[string]string{"body": `<w:p><w:commentRangeStart w:id="5"/><w:commentRangeEnd w:id="5"/>` +
			ref("commentReference", "5") + `</w:p>`, "comments": note("comment", "0")}, []string{"docx.comment-missing"}},
		{"range without end", map[string]string{"body": `<w:p><w:commentRangeStart w:id="0"/></w:p>`, "comments": note("comment", "0")},
			[]string{"docx.comment-range-unmatched"}},
		{"range without start", map[string]string{"body": `<w:p><w:commentRangeEnd w:id="0"/></w:p>`, "comments": note("comment", "0")},
			[]string{"docx.comment-range-unmatched"}},
		{"merge without start", map[string]string{"body": table(cell(`<w:vMerge/>`, "a"))}, []string{"docx.table-merge-orphan"}},
		{"merge of two widths", map[string]string{"body": table(cell(`<w:gridSpan w:val="2"/><w:vMerge w:val="restart"/>`, "a"), cell(`<w:vMerge/>`, ""))},
			[]string{"docx.table-merge-span-mismatch"}},
		{"row past the grid", map[string]string{"body": table(cell("", "a") + cell("", "b") + cell("", "c"))}, []string{"docx.table-grid-mismatch"}},
		{"span of nothing", map[string]string{"body": table(cell(`<w:gridSpan w:val="0"/>`, "a"))}, []string{"docx.table-span-invalid"}},
		{"columns", map[string]string{"body": `<w:sectPr><w:cols w:num="3" w:equalWidth="0"><w:col w:w="3000"/><w:col w:w="5000"/></w:cols></w:sectPr>`},
			[]string{"docx.section-columns-mismatch"}},
		{"revision id", map[string]string{"body": ins(`w:author="A"`)}, []string{"docx.revision-id-invalid"}},
		{"revision author", map[string]string{"body": ins(`w:id="1"`)}, []string{"docx.revision-author-missing"}},
		{"revision date", map[string]string{"body": ins(`w:id="1" w:author="A" w:date="soon"`)}, []string{"docx.revision-date-invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := open(t, parts(t, tc.parts))
			readAll(t, d)
			if got := codes(d); !slices.Equal(got, tc.want) {
				t.Fatalf("%v, want %v", got, tc.want)
			}
			for _, x := range d.Defects() {
				if x.Severity != diag.Repaired || x.Location.Part == "" {
					t.Error(x)
				}
			}
		})
	}
}

func TestMissingBody(t *testing.T) {
	pkg := opc.New()
	main, err := pkg.Add("/word/document.xml", ct+"document.main+xml", []byte("<w:document"+namespaces+"/>"))
	if err != nil {
		t.Fatal(err)
	}
	pkg.Relationships().Add(rels+"officeDocument", main)
	d, err := document.FromPackage(pkg)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Defects()) != 0 {
		t.Fatal("the main part was read on open")
	}
	readAll(t, d)
	if got := codes(d); !slices.Equal(got, []string{"docx.no-body"}) {
		t.Fatal(got)
	}
}

func TestStyleAndListFaultsNameTheirPart(t *testing.T) {
	d := open(t, parts(t, map[string]string{
		"body":      `<w:p><w:pPr><w:pStyle w:val="Gone"/><w:numPr><w:ilvl w:val="0"/><w:numId w:val="9"/></w:numPr></w:pPr></w:p>`,
		"styles":    `<w:style w:styleId="A"/><w:style w:styleId="A"/>`,
		"numbering": ``,
	}))
	for _, p := range paragraphs(t, d) {
		p.Format()
		p.ListLabel()
	}
	at := map[string]string{}
	for _, x := range d.Defects() {
		at[x.Code] = x.Location.Part
	}
	for code, part := range map[string]string{"docx.style-duplicate": "/word/styles.xml", "docx.style-missing": "/word/styles.xml",
		"docx.num-missing": "/word/numbering.xml"} {
		if at[code] != part {
			t.Errorf("%s is at %q, want %q", code, at[code], part)
		}
	}
}

func TestUnresolvableCellMark(t *testing.T) {
	body := `<w:p><w:r><w:rPr><w:cellDel w:id="4" w:author="A"/></w:rPr><w:t>cell</w:t></w:r></w:p>`
	d := open(t, parts(t, map[string]string{"body": body}))
	if err := d.AcceptAll(); err != nil {
		t.Fatal(err)
	}
	found := d.Defects()
	if len(found) != 1 || found[0].Code != "docx.revision-unresolvable" || found[0].Severity != diag.Dropped {
		t.Fatal(found)
	}
	if left, err := d.Revisions(); err != nil || len(left) != 1 {
		t.Fatal("the mark was not left in place", left, err)
	}
}

func TestExtractEquationsInLinearForm(t *testing.T) {
	run := func(s string) string { return `<m:r><m:t>` + s + `</m:t></m:r>` }
	m := ` xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math"`
	d := open(t, parts(t, map[string]string{"body": `<w:p><w:r><w:t xml:space="preserve">see </w:t></w:r><m:oMath` + m + `><m:f><m:num>` +
		run("a+b") + `</m:num><m:den>` + run("c") + `</m:den></m:f></m:oMath></w:p><w:p><m:oMathPara` + m + `><m:oMath><m:sSup><m:e>` +
		run("x") + `</m:e><m:sup>` + run("2") + `</m:sup></m:sSup></m:oMath></m:oMathPara></w:p>`}))
	text, err := d.ExtractText()
	if want := "see (a+b)/c\nx^2\n"; err != nil || text != want {
		t.Fatalf("%q %v, want %q", text, err, want)
	}
}
