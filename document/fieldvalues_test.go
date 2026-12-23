package document_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/document"
)

func ExampleDocument_UpdateFields_values() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	sum, _ := p.AddField("= 2 * 3", "")
	date, _ := p.AddField(`DATE \@ "yyyy-MM-dd"`, "")
	_, _ = d.UpdateFields(document.UpdateOptions{Time: time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)})
	fields, _ := d.Fields()
	fmt.Println(sum.Type(), date.Type(), fields[0].Result(), fields[1].Result())
	// Output: = DATE 6 2030-01-02
}

// Every type is computed from what the document says.
func TestUpdateFieldValues(t *testing.T) {
	d := document.New()
	props, err := d.Properties()
	if err != nil {
		t.Fatal(err)
	}
	for f, v := range map[docprops.Field]string{docprops.Creator: "Ann Lee", docprops.Title: "Plan", docprops.Revision: "4"} {
		if err := props.Set(f, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := props.SetTime(docprops.Created, time.Date(2020, 3, 4, 5, 6, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := props.SetCustom("Client", "Acme"); err != nil {
		t.Fatal(err)
	}
	body, _ := d.Body()
	cases := []struct{ code, want string }{
		{"AUTHOR", "Ann Lee"},
		{`TITLE \* Upper`, "PLAN"},
		{"REVNUM \\* Roman", "IV"},
		{"DOCPROPERTY client", "Acme"},
		{`CREATEDATE \@ "d MMMM yyyy"`, "4 March 2020"},
		{"CREATEDATE", "3/4/2020 5:06:00 AM"},
		{`INFO Title`, "Plan"},
		{"FILENAME", "plan.docx"},
		{`IF 1=1 "yes" "no"`, "yes"},
		{`IF "abc" = "a*" "yes" "no"`, "yes"},
		{`= 1/3`, "0.33"},
		{`= 1234.5 \# "#,##0.00"`, "1,234.50"},
		{"SYMBOL 0x41", "A"},
		{`SYMBOL 183 \f Symbol`, "\u00b7"},
		{`QUOTE "two words"`, "two words"},
		{"DATE", "old"}, // no time was given
		{"DOCPROPERTY Missing", "old"},
		{"MERGEFIELD Name", "old"},
	}
	for _, c := range cases {
		p, _ := body.AddParagraph("")
		if _, err := p.AddField(c.code, "old"); err != nil {
			t.Fatal(err)
		}
	}
	// Fields in the code of another are computed first.
	p, _ := body.AddParagraph("")
	outer, _ := p.AddField("IF ", "old")
	if _, err := outer.AppendField("AUTHOR", "nobody"); err != nil {
		t.Fatal(err)
	}
	if err := outer.AppendCode(` = "Ann Lee" "mine" "theirs"`); err != nil {
		t.Fatal(err)
	}
	report, err := d.UpdateFields(document.UpdateOptions{FileName: "/in/plan.docx"})
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := d.Fields()
	for i, c := range cases {
		if got := fields[i].Result(); got != c.want {
			t.Errorf("%s = %q, want %q", c.code, got, c.want)
		}
	}
	if got := fields[len(cases)].Result(); got != "mine" {
		t.Errorf("nested IF = %q", got)
	}
	var skipped []string
	for _, s := range report.Skipped {
		skipped = append(skipped, s.Type)
	}
	if want := []string{"DATE", "DOCPROPERTY", "MERGEFIELD"}; !slices.Equal(skipped, want) {
		t.Errorf("skipped %v, want %v", skipped, want)
	}
}

// REF, STYLEREF, NOTEREF and formulas over a table read other places.
func TestUpdateFieldReferences(t *testing.T) {
	d := document.New()
	if _, err := d.Styles().AddBuiltIn("heading 1"); err != nil {
		t.Fatal(err)
	}
	body, _ := d.Body()
	h, _ := body.AddParagraph("Scope")
	if err := h.SetStyle("heading 1"); err != nil {
		t.Fatal(err)
	}
	noted, _ := body.AddParagraph("a claim")
	from := document.Position{Paragraph: noted, Offset: 0}
	for range 2 {
		if _, err := d.AddFootnote(document.Position{Paragraph: noted, Offset: noted.Len()}, "source"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.AddBookmark("claim", from, document.Position{Paragraph: noted, Offset: noted.Len()}); err != nil {
		t.Fatal(err)
	}
	p, _ := body.AddParagraph("")
	for _, code := range []string{"NOTEREF claim", "STYLEREF 1", `STYLEREF "Heading 1" \p`, `REF claim \p`, "SECTION", "NUMWORDS"} {
		if _, err := p.AddField(code, "old"); err != nil {
			t.Fatal(err)
		}
	}
	table, err := body.AddTable([][]string{{"2", "$3.50"}, {"4", "5"}, {"", ""}})
	if err != nil {
		t.Fatal(err)
	}
	var cells []document.Paragraph
	for q := range table.Rows() {
		for c := range q.Cells() {
			for p := range c.Paragraphs() {
				cells = append(cells, p)
			}
		}
	}
	for i, code := range []string{"= SUM(ABOVE)", "= A1*B2+A2"} {
		if _, err := cells[4+i].AddField(code, "0"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.UpdateFields(document.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	fields, _ := d.Fields()
	var got []string
	for _, f := range fields {
		got = append(got, f.Result())
	}
	// NUMWORDS counts the body, the results stored at that time included.
	if want := []string{"1", "Scope", "above", "above", "1"}; !slices.Equal(got[:5], want) {
		t.Errorf("%q, want %q", got[:5], want)
	}
	if want := []string{"6", "14"}; !slices.Equal(got[6:], want) {
		t.Errorf("formulas %q, want %q", got[6:], want)
	}
}

// Codes that many fields add to, and deep formulas, stay within bounds.
func TestUpdateFieldBounds(t *testing.T) {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	outer, _ := p.AddField("QUOTE ", "old")
	for range 1500 {
		if _, err := outer.AppendField("AUTHOR", strings.Repeat("x", 100)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.AddField("= "+strings.Repeat("(", 1000)+"1"+strings.Repeat(")", 1000), "old"); err != nil {
		t.Fatal(err)
	}
	report, err := d.UpdateFields(document.UpdateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	fields, _ := d.Fields()
	if last := fields[len(fields)-1]; last.Result() != "old" || len(report.Skipped) == 0 {
		t.Errorf("too deep a formula gives %q", last.Result())
	}
}
