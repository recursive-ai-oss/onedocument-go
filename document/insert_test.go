package document_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"recursiveai.org/go/onedocument/document"
)

func ExampleStory_InsertParagraph() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		fmt.Println(err)
		return
	}
	if _, err := body.InsertParagraph(0, "Title"); err != nil {
		fmt.Println(err)
	}
	if _, err := body.InsertTable(1, [][]string{{"a", "b"}}); err != nil {
		fmt.Println(err)
	}
	fmt.Printf("%q\n", body.Text())
	// Output: "Title\na\tb\n"
}

func ExampleTable_Remove() {
	d := document.New()
	body, err := d.Body()
	if err != nil {
		fmt.Println(err)
		return
	}
	tbl, err := body.AddTable([][]string{{"a"}})
	if err != nil {
		fmt.Println(err)
		return
	}
	if err := tbl.Remove(); err != nil {
		fmt.Println(err)
	}
	for range body.Tables() {
		fmt.Println("a table is left")
	}
	fmt.Printf("%q\n", body.Text())
	// Output: ""
}

func ExampleDocument_WriteFlatTo() {
	var flat, zipped bytes.Buffer
	d := document.New()
	if _, err := d.WriteFlatTo(&flat); err != nil {
		fmt.Println(err)
	}
	if _, err := d.WriteZipTo(&zipped); err != nil {
		fmt.Println(err)
	}
	fmt.Println(strings.HasPrefix(flat.String(), "<?xml"), strings.HasPrefix(zipped.String(), "PK"))
	// Output: true true
}

// A table is set apart only from a table of its own style, with which it would
// otherwise be one (ECMA-376 Part 1, 17.4.37).
func TestInsertTableSeparation(t *testing.T) {
	d := open(t, parts(t, map[string]string{"body": `<w:tbl><w:tblPr/><w:tr><w:tc><w:p/></w:tc></w:tr></w:tbl>`}))
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	count := func() (n int) {
		for range body.Blocks() {
			n++
		}
		return n
	}
	if _, err := body.InsertTable(1, [][]string{{"x"}}); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 2 {
		t.Errorf("beside another style: %d blocks", got)
	}
	if _, err := body.InsertTable(1, [][]string{{"y"}}); err != nil {
		t.Fatal(err)
	}
	if got := count(); got != 4 {
		t.Errorf("beside its own style: %d blocks", got)
	}
	if _, err := body.InsertParagraph(9, ""); err == nil {
		t.Error("a paragraph was inserted past the end")
	}
}

func TestSetTextKeepsTheRun(t *testing.T) {
	d := open(t, parts(t, map[string]string{"body": `<w:p><w:r xmlns:x="urn:x" x:mark="1"><w:rPr><w:i/></w:rPr><w:t>a</w:t></w:r><w:r><w:t>b</w:t></w:r></w:p>`}))
	p := paragraphs(t, d)[0]
	if err := p.SetText("c"); err != nil {
		t.Fatal(err)
	}
	if got := string(p.Node().XML()); !strings.Contains(got, `x:mark="1"><w:rPr><w:i/></w:rPr><w:t>c</w:t></w:r></w:p>`) || strings.Count(got, "<w:r ") != 1 {
		t.Error(got)
	}
}

// What Word does where it differs from the standard ([MS-OI29500] 2.1.160,
// 2.1.230 and 2.1.246), and the toggles of ECMA-376 Part 1, 17.7.3.
func TestWordResolution(t *testing.T) {
	styles := `<w:docDefaults><w:rPrDefault><w:rPr><w:b/></w:rPr></w:rPrDefault></w:docDefaults>` +
		`<w:style w:type="paragraph" w:styleId="P"><w:rPr><w:b w:val="0"/><w:dstrike/><w:vanish/></w:rPr></w:style>` +
		`<w:style w:type="character" w:styleId="C"><w:rPr><w:dstrike/><w:vanish/></w:rPr></w:style>` +
		`<w:style w:type="table" w:styleId="T">` +
		`<w:tblStylePr w:type="band1Horz"><w:tcPr><w:shd w:val="clear" w:fill="111111"/></w:tcPr></w:tblStylePr>` +
		`<w:tblStylePr w:type="firstRow"><w:tcPr><w:shd w:val="clear" w:fill="222222"/></w:tcPr></w:tblStylePr></w:style>`
	row := `<w:tr><w:tc><w:p/></w:tc></w:tr>`
	d := open(t, parts(t, map[string]string{"styles": styles, "body": `<w:p><w:pPr><w:pStyle w:val="P"/></w:pPr><w:r><w:rPr><w:rStyle w:val="C"/></w:rPr><w:t>x</w:t></w:r></w:p>` +
		`<w:tbl><w:tblPr><w:tblStyle w:val="T"/></w:tblPr>` + row + row + `</w:tbl>`}))
	f := firstRun(paragraphs(t, d)[0]).Format()
	if f.Bold || !f.DoubleStrike || f.Hidden {
		t.Errorf("bold %v, double strike %v, hidden %v", f.Bold, f.DoubleStrike, f.Hidden)
	}
	if f.Size != 0 || f.ASCII != "" {
		t.Errorf("size %d and font %q where nothing sets them", f.Size, f.ASCII)
	}
	body, err := d.Body()
	if err != nil {
		t.Fatal(err)
	}
	for tbl := range body.Tables() {
		var fills []document.Color
		for c := range tbl.Logical().Cells() {
			fills = append(fills, c.Format().Fill)
		}
		if fmt.Sprint(fills) != "[222222 111111]" {
			t.Errorf("fills without a table look: %v", fills)
		}
	}
}

func firstRun(p document.Paragraph) (r document.Run) {
	for r = range p.Runs() {
		break
	}
	return r
}
