package schema_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema"
	"recursiveai.org/go/onedocument/schema/dml"
	"recursiveai.org/go/onedocument/schema/pml"
	"recursiveai.org/go/onedocument/schema/sml"
	"recursiveai.org/go/onedocument/schema/wml"
)

// A node of any tree becomes a view with a composite literal.
func Example() {
	d, _ := markup.Parse([]byte(`<w:p xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main">` +
		`<w:r><w:t>Hello</w:t></w:r></w:p>`))
	p := wml.P{Node: d.Root()}
	for r := range p.EachR() {
		fmt.Println(r.T().Value())
	}

	pPr, _ := p.EnsurePPr() // ahead of the runs, where the schema puts it
	jc, _ := pPr.EnsureJc()
	_ = jc.SetVal(wml.JcValueCenter)
	fmt.Println(string(d.Bytes()))
	// Output:
	// Hello
	// <w:p xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:pPr><w:jc w:val="center"/></w:pPr><w:r><w:t>Hello</w:t></w:r></w:p>
}

func Example_spreadsheet() {
	d, _ := markup.Parse([]byte(`<sheetData xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
		`<row r="1"><c r="A1"><v>42</v></c></row></sheetData>`))
	for row := range (sml.SheetData{Node: d.Root()}).EachRow() {
		for c := range row.EachC() {
			ref, _ := c.R()
			fmt.Println(ref, c.V().Value())
		}
	}
	// Output: A1 42
}

func Example_drawing() {
	d, _ := markup.Parse([]byte(`<a:spPr xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"/>`))
	fill, _ := dml.ShapeProperties{Node: d.Root()}.EnsureSolidFill()
	color, _ := fill.EnsureSrgbClr()
	_ = color.SetVal("FF8800")
	alpha, _ := color.AddAlpha()
	_ = alpha.SetVal(schema.Percent(50000))
	fmt.Println(string(d.Bytes()))
	// Output:
	// <a:spPr xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><a:solidFill><a:srgbClr val="FF8800"><a:alpha val="50000"/></a:srgbClr></a:solidFill></a:spPr>
}

func Example_presentation() {
	d, _ := markup.Parse([]byte(`<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main">` +
		`<p:sldSz cx="12192000" cy="6858000"/></p:presentation>`))
	cx, _ := pml.Presentation{Node: d.Root()}.SldSz().Cx()
	fmt.Println(cx.Points())
	// Output: 960
}

// The schemas are also data: what an element may hold, and in what order.
func ExampleSet_Type() {
	t := sml.Schema().Type(markup.Name{Space: sml.NS, Local: "CT_Row"})
	for _, c := range t.Children {
		fmt.Println(c.Rank, c.Local, c.TypeName, c.Many)
	}
	// Output:
	// 0 c CT_Cell true
	// 1 extLst CT_ExtensionList false
}
