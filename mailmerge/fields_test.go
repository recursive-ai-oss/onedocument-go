package mailmerge_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/mailmerge"
	"recursiveai.org/go/onedocument/markup"
)

const address = `ADDRESSBLOCK \f "<<_TITLE0_ >><<_FIRST0_>><< _LAST0_>><< _SUFFIX0_>>
<<_COMPANY_
>><<_STREET1_
>><<_STREET2_
>><<_CITY_>><<, _STATE_>><< _POSTAL_>><<
_COUNTRY_>>"`

// merged returns the text of the paragraphs of the one document a merge of the
// body makes.
func merged(t *testing.T, body string, record map[string]any, opts ...mailmerge.Option) string {
	t.Helper()
	result, err := mailmerge.Merge(withBody(t, body), []map[string]any{record}, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return texts(t, result.Documents[0])
}

// nested writes a field whose code holds the fields among the parts.
func nested(parts ...string) string {
	var b strings.Builder
	b.WriteString(`<w:r><w:fldChar w:fldCharType="begin"/></w:r>`)
	for _, p := range parts {
		if !strings.HasPrefix(p, "<w:r>") {
			p = `<w:r><w:instrText xml:space="preserve">` + markup.Escape(p) + `</w:instrText></w:r>`
		}
		b.WriteString(p)
	}
	b.WriteString(`<w:r><w:fldChar w:fldCharType="separate"/></w:r><w:r><w:t>old</w:t></w:r><w:r><w:fldChar w:fldCharType="end"/></w:r>`)
	return b.String()
}

// blocks writes the body of a document as paragraphs and tables, a table as
// its rows of cells.
func blocks(t *testing.T, file []byte) string {
	t.Helper()
	d, err := document.OpenBytes(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := d.Package().MainPart().Data()
	if err != nil {
		t.Fatal(err)
	}
	tree, err := markup.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	var text func(markup.Node) string
	text = func(n markup.Node) string {
		switch n.LocalName() {
		case "t":
			return n.Text()
		case "instrText", "pPr", "rPr", "tblPr", "tblGrid", "trPr", "tcPr", "sectPr":
			return ""
		}
		var parts []string
		for c := range n.Elements() {
			if x := text(c); x != "" || c.LocalName() == "tc" {
				parts = append(parts, x)
			}
		}
		switch n.LocalName() {
		case "tbl":
			return "[" + strings.Join(parts, ";") + "]"
		case "tr":
			return strings.Join(parts, ",")
		}
		return strings.Join(parts, "")
	}
	var out []string
	for body := range tree.Root().Elements() {
		for n := range body.Elements() {
			if n.LocalName() != "sectPr" {
				out = append(out, text(n))
			}
		}
	}
	return strings.Join(out, "|")
}

// withSettings gives a document the mail merge settings written in mailMerge.
func withSettings(t *testing.T, d *document.Document, mailMerge string) *document.Document {
	t.Helper()
	if err := d.SetMailMergeSettings(document.MailMergeSettings{}); err != nil {
		t.Fatal(err)
	}
	d.Package().Part("/word/settings.xml").SetData([]byte(`<w:settings xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		mailMerge + `</w:settings>`))
	var b bytes.Buffer
	if _, err := d.Package().WriteTo(&b); err != nil {
		t.Fatal(err)
	}
	out, err := document.OpenBytes(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAddressBlock(t *testing.T) {
	full := map[string]any{"Title": "Dr.", "First Name": "Ada", "surname": "King", "Company": "Engines",
		"street": "1 Mill Lane", "City": "Austin", "State": "TX", "zip": 73301, "Country": "United States"}
	bare := map[string]any{"LastName": "King", "City": "Austin"}
	german := map[string]any{"Last Name": "Zuse", "Street": "Ring 2", "City": "Bonn", "State": "NRW", "Zip": "53111",
		"Country": "Deutschland"}
	for _, c := range []struct {
		name, code string
		record     map[string]any
		want       string
	}{
		{"all parts", address, full, "Dr. Ada King\nEngines\n1 Mill Lane\nAustin, TX 73301\nUnited States"},
		{"empty parts", address, bare, "King\nAustin"},
		{"no state", address, map[string]any{"City": "Austin", "Zip": "1"}, "Austin 1"},
		{"no city", address, map[string]any{"State": "TX", "Zip": "1"}, "TX 1"},
		{"country omitted", address + ` \c 0`, full, "Dr. Ada King\nEngines\n1 Mill Lane\nAustin, TX 73301"},
		{"country excluded", address + ` \c 2 \e "Canada" \e "U.S.A."`, full, "Dr. Ada King\nEngines\n1 Mill Lane\nAustin, TX 73301"},
		{"country not excluded", address + ` \c 2 \e "Canada"`, full, "Dr. Ada King\nEngines\n1 Mill Lane\nAustin, TX 73301\nUnited States"},
		{"c 1 beats e", address + ` \c 1 \e "United States"`, full, "Dr. Ada King\nEngines\n1 Mill Lane\nAustin, TX 73301\nUnited States"},
		{"by country", address + ` \d`, german, "Zuse\nRing 2\n53111 Bonn\nDeutschland"},
		{"not by country", address, german, "Zuse\nRing 2\nBonn, NRW 53111\nDeutschland"},
		{"britain", `ADDRESSBLOCK \d`, map[string]any{"City": "Leeds", "Postcode": "LS1 1AA", "Country": "UK"}, "Leeds\nLS1 1AA\nUK"},
		{"japan in Latin script", `ADDRESSBLOCK \d \c 0`, map[string]any{"Last Name": "Sato", "City": "Chiyoda", "State": "Tokyo",
			"Zip": "100-0001", "Country": "Japan"}, "Sato\nChiyoda, Tokyo\n100-0001"},
		{"japan", `ADDRESSBLOCK \d \c 0`, map[string]any{"Last Name": "佐藤", "Street": "千代田1-1", "State": "東京都",
			"Zip": "100-0001", "Country": "JP"}, "〒100-0001\n東京都\n千代田1-1\n佐藤"},
		{"prefix", `ADDRESSBLOCK \d \c 0`, map[string]any{"City": "Riga", "Zip": "1073", "Country": "LVA"}, "Riga, LV-1073"},
		{"prefix given", `ADDRESSBLOCK \d \c 0`, map[string]any{"Zip": "L-1234", "City": "Dudelange", "Country": "Luxembourg"},
			"L-1234 Dudelange"},
		{"separator alone", `ADDRESSBLOCK \d \c 0`, map[string]any{"State": "PR", "Zip": "85070-200", "Country": "Brasil"},
			"PR\n85070-200"},
		{"korean", `ADDRESSBLOCK \d \c 0`, map[string]any{"Last Name": "홍길동", "Street": "도움5로 19", "State": "세종특별자치시",
			"Zip": "30114", "Country": "대한민국"}, "세종특별자치시 도움5로 19\n홍길동\n30114"},
		{"switzerland", `ADDRESSBLOCK \d \c 0`, map[string]any{"City": "Bern", "Zip": "CH-3000", "Country": "CH"}, "CH-3000 Bern"},
		{"language", `ADDRESSBLOCK \l 1031 \c 0`, map[string]any{"City": "Bonn", "Zip": "53111"}, "53111 Bonn"},
		{"carriage returns", "ADDRESSBLOCK \\f \"<<_LAST0_>>\r<<_CITY_>>\"", full, "King\nAustin"},
	} {
		if got := merged(t, para(fld(markup.Escape(c.code))), c.record); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestGreetingLine(t *testing.T) {
	const code = `GREETINGLINE \f "<<_BEFORE_ Dear >><<_TITLE0_>><< _LAST0_>><< _SUFFIX0_>><<_AFTER_ ,>>" \l 1033 \e "Dear Sir or Madam,"`
	for _, c := range []struct {
		code   string
		record map[string]any
		want   string
	}{
		{code, map[string]any{"Title": "Ms.", "Surname": "King", "Suffix": "Jr."}, "Dear Ms. King Jr.,"},
		{code, map[string]any{"Title": "Ms.", "Surname": "King"}, "Dear Ms. King,"},
		{code, map[string]any{"Title": "Ms."}, "Dear Sir or Madam,"},
		{code, map[string]any{"Surname": "King"}, "Dear Sir or Madam,"},
		{`GREETINGLINE \c "<<_BEFORE_ Hi >><<_FIRST0_>><<_AFTER_ !>>" \c "Hello!"`, map[string]any{"First": "Ada"}, "Hi Ada!"},
		{`GREETINGLINE \c "<<_BEFORE_ Hi >><<_FIRST0_>><<_AFTER_ !>>" \c "Hello!"`, map[string]any{}, "Hello!"},
		{`GREETINGLINE`, map[string]any{"Title": "Mr.", "LastName": "Zuse"}, "Dear Mr. Zuse,"},
	} {
		if got := merged(t, para(fld(markup.Escape(c.code))), c.record); got != c.want {
			t.Errorf("%v: %q, want %q", c.record, got, c.want)
		}
	}
	// With nothing to say the paragraph goes.
	if got := merged(t, para(fld(`GREETINGLINE`))+para(text("x")), map[string]any{}); got != "x" {
		t.Errorf("empty greeting: %q", got)
	}
}

func TestFieldMap(t *testing.T) {
	body := para(fld(markup.Escape(`ADDRESSBLOCK \f "<<_FIRST0_>><< _LAST0_>>"`))) + para(fld(`MERGEFIELD "Last Name" \m`))
	mapping := `<w:mailMerge><w:mainDocumentType w:val="formLetters"/><w:odso>` +
		`<w:fieldMapData><w:type w:val="dbColumn"/><w:name w:val="vn"/><w:mappedName w:val="First Name"/></w:fieldMapData>` +
		`<w:fieldMapData><w:type w:val="dbColumn"/><w:name w:val="nn"/><w:mappedName w:val="Last Name"/></w:fieldMapData>` +
		`</w:odso></w:mailMerge>`
	record := []map[string]any{{"vn": "Ada", "nn": "King", "First Name": "no", "family": "Byron"}}
	for _, c := range []struct {
		opts []mailmerge.Option
		want string
	}{
		{nil, "Ada King|King"},
		{[]mailmerge.Option{mailmerge.WithFieldMap(map[string]string{"last name": "family", "First Name": ""})}, "Byron|Byron"},
	} {
		doc := withSettings(t, withBody(t, body), mapping)
		result, err := mailmerge.Merge(doc, record, c.opts...)
		if err != nil {
			t.Fatal(err)
		}
		if got := texts(t, result.Documents[0]); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestCompare(t *testing.T) {
	record := map[string]any{"Code": "98552", "Number": 5, "Rating": 12, "Total": 1200}
	code := nested("MERGEFIELD Code")
	for _, c := range []struct{ body, want string }{
		{nested(`COMPARE "`, code, `" = "985*"`), "1"},
		{nested(`COMPARE `, code, ` <> "985??"`), "0"},
		{nested(`COMPARE `, nested("MERGEFIELD Number"), `>=6`), "0"},
		{nested(`IF `, nested(`COMPARE `, code, ` = "9*"`), ` = 1 "yes" "no"`), "yes"},
		{nested(`IF `, nested(`= OR(`, nested(`COMPARE `, nested("MERGEFIELD Number"), ` >= 4`), `, `,
			nested(`COMPARE `, nested("MERGEFIELD Rating"), ` <= 9`), `)`), ` = 1 "poor" "fine"`), "poor"},
		{nested(`= `, nested(`MERGEFIELD Total \# "#,##0"`), ` + 1`), "1201"},
	} {
		if got := merged(t, para(c.body), record); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestDatabase(t *testing.T) {
	var asked []mailmerge.DatabaseQuery
	rows := mailmerge.WithDatabase(func(_ context.Context, q mailmerge.DatabaseQuery) (*mailmerge.DatabaseResult, error) {
		asked = append(asked, q)
		return &mailmerge.DatabaseResult{Columns: []string{"Item", "Price"}, Rows: [][]any{{"a", 1}, {"<b>", 2.5}, {"c"}}}, nil
	})
	body := para(text("before "), nested(`DATABASE \d "x.mdb" \c "DSN=x" \s "select * where n = '`, nested("MERGEFIELD Name"),
		`'" \h \f "2" \t "3"`), text(" after"))
	result, err := mailmerge.Merge(withBody(t, body), []map[string]any{{"Name": "Ada"}}, rows)
	if err != nil {
		t.Fatal(err)
	}
	if want := (mailmerge.DatabaseQuery{Connection: "DSN=x", Source: "x.mdb", SQL: "select * where n = 'Ada'"}); !slices.Equal(asked, []mailmerge.DatabaseQuery{want}) {
		t.Errorf("asked %q", asked)
	}
	if got, want := blocks(t, result.Documents[0]), "before |[Item,Price;<b>,2.5;c,]| after"; got != want {
		t.Errorf("%q, want %q", got, want)
	}

	// Alone in the body, only the table and the paragraph after it stay.
	result, err = mailmerge.Merge(withBody(t, para(fld(`DATABASE`))), nil, rows)
	if err != nil || len(result.Documents) != 0 {
		t.Fatal(err, len(result.Documents))
	}
	result, err = mailmerge.Merge(withBody(t, para(fld(`DATABASE`))+para(text("end"))), map[string]any{}, rows)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := blocks(t, result.Documents[0]), "[a,1;<b>,2.5;c,]|end"; got != want {
		t.Errorf("%q, want %q", got, want)
	}

	// A field updated before holds a table and spans paragraphs; one in a cell
	// leaves the cell ending in a paragraph; the simple form works too.
	spanning := para(`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText>DATABASE \t "1"</w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`) +
		`<w:tbl><w:tblPr/><w:tblGrid><w:gridCol/></w:tblGrid><w:tr><w:tc>` + para(text("old")) + `</w:tc></w:tr></w:tbl>` +
		para(`<w:r><w:fldChar w:fldCharType="end"/></w:r>`)
	for _, c := range []struct{ body, want string }{
		{spanning + para(text("end")), "[a,1]|end"},
		{`<w:tbl><w:tblPr/><w:tblGrid><w:gridCol/></w:tblGrid><w:tr><w:tc>` + para(fld(`DATABASE \t "1"`)) + `</w:tc></w:tr></w:tbl>`, "[[a,1]]"},
		{para(`<w:fldSimple w:instr="DATABASE \t 1"/>`, text("tail")), "[a,1]|tail"},
	} {
		result, err = mailmerge.Merge(withBody(t, c.body), map[string]any{}, rows)
		if err != nil {
			t.Fatal(err)
		}
		if got := blocks(t, result.Documents[0]); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}

	// Without a database, and with one that does not answer, the field stays.
	none := mailmerge.WithDatabase(func(context.Context, mailmerge.DatabaseQuery) (*mailmerge.DatabaseResult, error) { return nil, nil })
	for _, opts := range [][]mailmerge.Option{nil, {none}} {
		result, err = mailmerge.Merge(withBody(t, para(fld(`DATABASE \h`))), map[string]any{}, opts...)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(result.Defects, func(d diag.Defect) bool { return d.Code == "mailmerge.field-unsupported" }) {
			t.Errorf("defects %v", result.Defects)
		}
	}
	broken := errors.New("gone")
	_, err = mailmerge.Merge(withBody(t, para(fld(`DATABASE`))), map[string]any{}, mailmerge.WithDatabase(
		func(context.Context, mailmerge.DatabaseQuery) (*mailmerge.DatabaseResult, error) { return nil, broken }))
	if !errors.Is(err, broken) {
		t.Errorf("error %v", err)
	}
	var limit *diag.LimitError
	_, err = mailmerge.Merge(withBody(t, para(fld(`DATABASE`))), map[string]any{}, rows, mailmerge.MaxOutputBytes(100))
	if !errors.As(err, &limit) {
		t.Errorf("error %v", err)
	}
}

func ExampleWithFieldMap() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	p.AddSimpleField(`GREETINGLINE \f "<<_BEFORE_ Dear >><<_FIRST0_>><<_AFTER_ ,>>"`, "«GreetingLine»")
	result, err := mailmerge.Merge(d, []map[string]any{{"vorname": "Ada"}},
		mailmerge.WithFieldMap(map[string]string{"First Name": "vorname"}))
	if err != nil {
		fmt.Println(err)
		return
	}
	made, _ := document.OpenBytes(result.Documents[0])
	text, _ := made.Body()
	fmt.Println(strings.TrimSpace(text.Text()))
	// Output: Dear Ada,
}

func ExampleWithDatabase() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	p.AddSimpleField(`DATABASE \s "select name from people" \h`, "")
	result, err := mailmerge.Merge(d, map[string]any{}, mailmerge.WithDatabase(
		func(_ context.Context, q mailmerge.DatabaseQuery) (*mailmerge.DatabaseResult, error) {
			// No query is run by the package: answer as you see fit.
			fmt.Println(q.SQL)
			return &mailmerge.DatabaseResult{Columns: []string{"Name"}, Rows: [][]any{{"Ada"}}}, nil
		}))
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(len(result.Documents))
	// Output:
	// select name from people
	// 1
}

func FuzzAddressFormat(f *testing.F) {
	f.Add(address, "Ring 2", "DE")
	f.Add(`GREETINGLINE \f "<<_BEFORE_ Dear >><<_LAST0_>><<" \e "x"`, "", "JP")
	f.Add(`ADDRESSBLOCK \d \l de-DE \c 2 \e "`, "%n%", "日本")
	f.Fuzz(func(t *testing.T, code, value, country string) {
		if strings.ContainsFunc(code, func(r rune) bool { return r < 0x20 && r != '\n' || r == 0xfffd || r == 0xfffe || r == 0xffff }) {
			t.Skip()
		}
		result, err := mailmerge.Merge(withBody(t, para(fld(markup.Escape(code)))),
			[]map[string]any{{"Last Name": value, "Street": value, "City": value, "Country": country}}, mailmerge.MaxOutputBytes(1<<20))
		var limit *diag.LimitError
		if errors.As(err, &limit) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := document.OpenBytes(result.Documents[0]); err != nil {
			t.Fatal(err)
		}
	})
}
