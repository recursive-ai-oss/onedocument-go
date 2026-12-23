package document_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/markup"
)

// breaks puts a paragraph on the page that the page breaks before it make.
type breaks map[markup.Node]int

func (b breaks) PageCount() int { return len(b) }
func (b breaks) PageLabel(p markup.Node) (string, bool) {
	n, ok := b[p]
	return fmt.Sprint(n), ok
}

func paginate(d *document.Document) (document.Pages, error) {
	body, err := d.Body()
	if err != nil {
		return nil, err
	}
	out, page := breaks{}, 1
	for p := range body.Paragraphs() {
		if p.Format().PageBreakBefore {
			page++
		}
		out[p.Node()] = page
	}
	return out, nil
}

func mark(instr string) string {
	return `<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText xml:space="preserve"> ` + instr +
		` </w:instrText></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`
}

func onPages(marks ...string) string {
	var b strings.Builder
	for _, m := range marks {
		b.WriteString(`<w:p><w:pPr><w:pageBreakBefore/></w:pPr>` + m + `</w:p>`)
	}
	return b.String()
}

func TestUpdateIndexAndAuthorities(t *testing.T) {
	entries := onPages(
		mark(`XE "Banana"`)+mark(`TA \l "Smith v. Jones" \s "Smith" \c 1`),
		mark(`XE "Apple:green" \b`)+mark(`TA \l "A Statute Act" \s "Act" \c 2`),
		mark(`XE "Apple"`)+mark(`TA \s "Smith"`),
		mark(`XE "Apple"`)+mark(`XE "Cherry" \t "See Banana"`),
		mark(`XE "Ratio 1\:2" \f "n"`),
	)
	for _, tc := range []struct {
		code string
		want []string
	}{
		{`INDEX`, []string{"Apple, 4, 5", "green, 3", "Banana, 2", "Cherry. See Banana"}},
		{`INDEX \h "- A -" \p "a-b" \e "  " \l ";"`, []string{"- A -", "Apple  4;5", "green  3", "- B -", "Banana  2"}},
		{`INDEX \r \p "a-a"`, []string{"Apple, 4, 5: green, 3"}},
		{`INDEX \f "n"`, []string{"Ratio 1:2, 6"}},
		{`INDEX \f "none"`, []string{"No index entries found."}},
		{`TOA \c "1"`, []string{"Smith v. Jones\t2, 4"}},
		{`TOA \h \e ": "`, []string{"Cases", "Smith v. Jones: 2, 4", "Statutes", "A Statute Act: 3"}},
	} {
		t.Run(tc.code, func(t *testing.T) {
			d := open(t, parts(t, map[string]string{"body": `<w:p>` + field(tc.code, "old") + `</w:p>` + entries}))
			report, err := d.UpdateFields(document.UpdateOptions{Paginate: paginate})
			if err != nil || report.Updated != 1 || len(report.Skipped) != 0 {
				t.Fatal(report, err)
			}
			// A second update leaves the text as it is.
			for range 2 {
				fields, err := d.Fields()
				if err != nil {
					t.Fatal(err)
				}
				got := strings.Split(strings.Trim(fields[0].Result(), "\n"), "\n")
				if !slices.Equal(got, tc.want) {
					t.Fatalf("%q, want %q", got, tc.want)
				}
				if _, err := d.UpdateFields(document.UpdateOptions{Paginate: paginate}); err != nil {
					t.Fatal(err)
				}
				d = open(t, save(t, d))
			}
		})
	}
}

func TestListsThatCannotBeBuiltAreReported(t *testing.T) {
	body := `<w:p>` + field("INDEX", "old") + `</w:p><w:p>` + field(`TOA \z`, "old") + `</w:p>` + onPages(mark(`XE "A"`))
	d := open(t, parts(t, map[string]string{"body": body}))
	report, err := d.UpdateFields(document.UpdateOptions{})
	if err != nil || report.Updated != 0 || len(report.Skipped) != 2 {
		t.Fatal(report, err)
	}
}

// The section break that closes the columns an index is set in stays.
func TestIndexKeepsItsSectionBreak(t *testing.T) {
	body := `<w:p><w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> INDEX \c "2" </w:instrText></w:r>` +
		`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>old</w:t></w:r></w:p>` +
		`<w:p><w:pPr><w:sectPr><w:cols w:num="2"/></w:sectPr></w:pPr></w:p>` +
		`<w:p><w:r><w:fldChar w:fldCharType="end"/></w:r></w:p>` + onPages(mark(`XE "A"`), mark(`XE "B"`))
	d := open(t, parts(t, map[string]string{"body": body}))
	if report, err := d.UpdateFields(document.UpdateOptions{Paginate: paginate}); err != nil || report.Updated != 1 {
		t.Fatal(report, err)
	}
	sections, err := d.Sections()
	if err != nil || len(sections) != 2 || sections[0].Setup().Columns != 2 {
		t.Fatal(len(sections), err)
	}
	var first []string
	for b := range sections[0].Blocks() {
		first = append(first, b.(document.Paragraph).Text())
	}
	if !slices.Equal(first, []string{"A, 2", "B, 3"}) {
		t.Fatalf("%q", first)
	}
}
