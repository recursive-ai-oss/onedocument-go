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

// wordWith builds a Word package with the body and further parts, each related
// from the main part, or from the package for document properties.
func wordWith(body string, extra ...[3]string) []byte {
	types := `<Types xmlns="` + pkg + `/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Override PartName="/word/document.xml" ContentType="` + ct + `document.main+xml"/>`
	var own, root string
	var parts [][2]string
	for i, e := range extra {
		name, kind, content := e[0], e[1], e[2]
		id := "rIdX" + string(rune('a'+i))
		if strings.HasPrefix(name, "docProps/") {
			root += `<Relationship Id="` + id + `" Type="` + rels + `/` + kind + `" Target="` + name + `"/>`
		} else {
			own += `<Relationship Id="` + id + `" Type="` + rels + `/` + kind + `" Target="/` + name + `"/>`
		}
		type_ := ct + kind + "+xml"
		if kind == "custom-properties" || kind == "core-properties" {
			type_ = "application/vnd.openxmlformats-package.core-properties+xml"
		} else if kind == "customXml" {
			type_ = "application/xml"
		}
		types += `<Override PartName="/` + name + `" ContentType="` + type_ + `"/>`
		parts = append(parts, [2]string{name, content})
	}
	return archive(append([][2]string{
		{"[Content_Types].xml", types + `</Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels +
			`/officeDocument" Target="word/document.xml"/>` + root + `</Relationships>`},
		{"word/_rels/document.xml.rels", `<Relationships xmlns="` + pkg + `/relationships">` + own + `</Relationships>`},
		{"word/document.xml", `<w:document xmlns:w="` + w + `"><w:body>` + body + `</w:body></w:document>`},
	}, parts...))
}

func run(text string) string { return `<w:p><w:r><w:t>` + text + `</w:t></w:r></w:p>` }

func TestHiddenByTableStyleCondition(t *testing.T) {
	cell := func(text string) string { return `<w:tc><w:tcPr/>` + run(text) + `</w:tc>` }
	body := `<w:tbl><w:tblPr><w:tblStyle w:val="Ghost"/><w:tblLook w:firstRow="1" w:noHBand="1" w:noVBand="1"/></w:tblPr>` +
		`<w:tblGrid><w:gridCol/></w:tblGrid><w:tr>` + cell("Quillfeather") + `</w:tr><w:tr>` + cell("Sandpiper") + `</w:tr></w:tbl><w:p/>`
	styles := `<w:styles xmlns:w="` + w + `"><w:style w:type="table" w:styleId="Ghost"><w:name w:val="Ghost"/>` +
		`<w:tblStylePr w:type="firstRow"><w:rPr><w:vanish/></w:rPr></w:tblStylePr></w:style></w:styles>`
	out, report, err := inspect.Sanitize(wordWith(body, [3]string{"word/styles.xml", "styles", styles}))
	if err != nil {
		t.Fatal(err)
	}
	if got := part(t, out, "word/document.xml"); strings.Contains(got, "Quillfeather") || !strings.Contains(got, "Sandpiper") {
		t.Error(got, report.Statuses[inspect.HiddenText])
	}
}

func TestHiddenListLabel(t *testing.T) {
	numbering := `<w:numbering xmlns:w="` + w + `"><w:abstractNum w:abstractNumId="0"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/>` +
		`<w:lvlText w:val="Quillfeather %1."/><w:rPr><w:vanish/></w:rPr></w:lvl></w:abstractNum></w:numbering>`
	out, _, err := inspect.Sanitize(wordWith(run("Sandpiper"), [3]string{"word/numbering.xml", "numbering", numbering}))
	if err != nil {
		t.Fatal(err)
	}
	if got := part(t, out, "word/numbering.xml"); strings.Contains(got, "Quillfeather") || !strings.Contains(got, `w:val=" %1."`) {
		t.Error(got)
	}
}

func TestPropertiesLookedForOutsideTheText(t *testing.T) {
	core := `<cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/">` +
		`<dc:title>Quillfeather report</dc:title></cp:coreProperties>`
	props := [3]string{"docProps/core.xml", "core-properties", core}
	// A heading that says what the title says is not a leak.
	_, report, err := inspect.Sanitize(wordWith(run("Quillfeather report"), props))
	if err != nil || !report.Verified || len(report.Copies) != 0 {
		t.Fatal(err, report.Copies, report.Unsearched)
	}
	// Data kept beside the document is not shown by it.
	_, report, err = inspect.Sanitize(wordWith(run("x"), props,
		[3]string{"customXml/item1.xml", "customXml", `<a>Quillfeather report</a>`}), inspect.Only(inspect.Properties))
	if err != nil || report.Verified || !slices.ContainsFunc(report.Copies, func(f inspect.Finding) bool {
		return f.Category == inspect.Properties && f.Part == "/customXml/item1.xml"
	}) {
		t.Fatal(err, report.Copies)
	}
}

// sheetWith builds a workbook of one worksheet with the given content and one
// link from a row that has no element.
func sheetWith(content string) []byte {
	const s = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	const c = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	return archive([][2]string{
		{"[Content_Types].xml", `<Types xmlns="` + pkg + `/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="` + c + `sheet.main+xml"/><Override PartName="/xl/s.xml" ContentType="` + c + `worksheet+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="` + pkg + `/relationships"><Relationship Id="rId1" Type="` + rels + `/worksheet" Target="s.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="` + s + `" xmlns:r="` + rels + `"><sheets><sheet name="S" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/s.xml", `<worksheet xmlns="` + s + `">` + content + `</worksheet>`},
	})
}

func TestRowsAndColumnsOfNoSize(t *testing.T) {
	cell := func(ref, text string) string {
		return `<c r="` + ref + `" t="inlineStr"><is><t>` + text + `</t></is></c>`
	}
	for name, content := range map[string]string{
		"hidden by default": `<sheetFormatPr defaultRowHeight="15" zeroHeight="1"/><sheetData><row r="1">` + cell("A1", "shown") + `</row></sheetData>` +
			`<hyperlinks><hyperlink ref="A9" location="A1" tooltip="Quillfeather"/></hyperlinks>`,
		"row height":   `<sheetData><row r="1">` + cell("A1", "shown") + `</row><row r="2" ht="0" customHeight="1">` + cell("A2", "Quillfeather") + `</row></sheetData>`,
		"column width": `<cols><col min="2" max="2" width="0" customWidth="1"/></cols><sheetData><row r="1">` + cell("A1", "shown") + cell("B1", "Quillfeather") + `</row></sheetData>`,
	} {
		out, report, err := inspect.Sanitize(sheetWith(content))
		if err != nil {
			t.Fatal(name, err)
		}
		if got := part(t, out, "xl/s.xml"); strings.Contains(got, "Quillfeather") || !strings.Contains(got, "shown") {
			t.Error(name, got, report.Statuses[inspect.HiddenRowsColumns])
		}
	}
}
