package bench

// The inputs, written by hand from the specifications so that no library
// under test has a hand in them (the .xlsb is the exception: see makeXLSB).

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
)

const (
	columns    = 10
	streamRows = 100_000
	editRows   = 20_000
	xlsRows    = 20_000
	calcRows   = 5_000
	paragraphs = 2_000
)

// value is the cell of the value sheet at row i and column j, both from 0.
func value(i, j int) any {
	switch j {
	case 0:
		return i
	case 1:
		return float64(i) * 0.25
	case 2:
		return "item-" + strconv.Itoa(i%1000)
	case 3:
		return "region-" + strconv.Itoa(i%8)
	case 4:
		return i%2 == 1
	case 5:
		return float64(i*7919%100000) / 100
	case 6: // a date, shown with number format 14
		return 40000 + i%3000
	case 7:
		return i % 97
	case 8:
		return fmt.Sprintf("sku-%07d", i)
	}
	return float64(i%1000) / 8
}

// digest is what a reader of the value sheet must have seen. Column 6 is left
// out of the sum, because libraries differ in what they make of a date.
type digest struct {
	cells, chars, trues int
	sum                 float64
}

func (d *digest) number(col int, v float64) {
	d.cells++
	if col != 6 {
		d.sum += v
	}
}

func (d *digest) text(s string) { d.cells++; d.chars += len(s) }

func (d *digest) boolean(v bool) {
	d.cells++
	if v {
		d.trues++
	}
}

// field takes a value a library gives only as text.
func (d *digest) field(col int, s string) error {
	switch col {
	case 2, 3, 8:
		d.text(s)
	case 4:
		d.boolean(s == "1" || strings.EqualFold(s, "true"))
	case 6:
		d.cells++
	default:
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return fmt.Errorf("column %d: %w", col, err)
		}
		d.number(col, v)
	}
	return nil
}

func (d digest) String() string {
	return fmt.Sprintf("cells=%d chars=%d trues=%d sum=%.4f", d.cells, d.chars, d.trues, d.sum)
}

func valueDigest(rows int) digest {
	var d digest
	for i := range rows {
		for j := range columns {
			switch v := value(i, j).(type) {
			case int:
				d.number(j, float64(v))
			case float64:
				d.number(j, v)
			case string:
				d.text(v)
			case bool:
				d.boolean(v)
			}
		}
	}
	return d
}

func zipped(parts ...string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for i := 0; i < len(parts); i += 2 {
		f, err := w.Create(parts[i])
		if err != nil {
			panic(err)
		}
		if _, err := f.Write([]byte(parts[i+1])); err != nil {
			panic(err)
		}
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return b.Bytes()
}

const (
	header  = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	pkgNS   = "http://schemas.openxmlformats.org/package/2006/"
	relNS   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	mainNS  = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	wordNS  = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	ooxmlCT = "application/vnd.openxmlformats-officedocument."
)

func contentTypes(overrides ...string) string {
	var b strings.Builder
	b.WriteString(header + `<Types xmlns="` + pkgNS + `content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>`)
	for i := 0; i < len(overrides); i += 2 {
		fmt.Fprintf(&b, `<Override PartName="%s" ContentType="%s%s+xml"/>`, overrides[i], ooxmlCT, overrides[i+1])
	}
	b.WriteString(`</Types>`)
	return b.String()
}

// rels takes pairs of relationship type and target.
func rels(pairs ...string) string {
	var b strings.Builder
	b.WriteString(header + `<Relationships xmlns="` + pkgNS + `relationships">`)
	for i := 0; i < len(pairs); i += 2 {
		fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="%s/%s" Target="%s"/>`, i/2+1, relNS, pairs[i], pairs[i+1])
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}

type sharedStrings struct {
	list  []string
	index map[string]int
}

func (s *sharedStrings) id(v string) int {
	if i, ok := s.index[v]; ok {
		return i
	}
	if s.index == nil {
		s.index = map[string]int{}
	}
	s.index[v] = len(s.list)
	s.list = append(s.list, v)
	return len(s.list) - 1
}

func column(j int) string { return string(rune('A' + j)) }

const styles = header + `<styleSheet xmlns="` + mainNS + `"><fonts count="1"><font><sz val="11"/><name val="Liberation Sans"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="14" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`

// workbook packs worksheets, given as pairs of name and sheetData content.
func workbook(sst *sharedStrings, sheets ...string) []byte {
	var list, types, parts []string
	var book strings.Builder
	book.WriteString(header + `<workbook xmlns="` + mainNS + `" xmlns:r="` + relNS + `"><sheets>`)
	types = []string{"/xl/workbook.xml", "spreadsheetml.sheet.main", "/xl/styles.xml", "spreadsheetml.styles", "/xl/sharedStrings.xml", "spreadsheetml.sharedStrings"}
	for i := 0; i < len(sheets); i += 2 {
		n := i/2 + 1
		name := fmt.Sprintf("worksheets/sheet%d.xml", n)
		fmt.Fprintf(&book, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, sheets[i], n, n)
		list = append(list, "worksheet", name)
		types = append(types, "/xl/"+name, "spreadsheetml.worksheet")
		parts = append(parts, "xl/"+name, header+`<worksheet xmlns="`+mainNS+`"><sheetData>`+sheets[i+1]+`</sheetData></worksheet>`)
	}
	book.WriteString(`</sheets></workbook>`)
	list = append(list, "styles", "styles.xml", "sharedStrings", "sharedStrings.xml")
	var s strings.Builder
	fmt.Fprintf(&s, `%s<sst xmlns="%s" uniqueCount="%d">`, header, mainNS, len(sst.list))
	for _, v := range sst.list {
		s.WriteString("<si><t>" + v + "</t></si>")
	}
	s.WriteString("</sst>")
	return zipped(append(parts,
		"[Content_Types].xml", contentTypes(types...),
		"_rels/.rels", rels("officeDocument", "xl/workbook.xml"),
		"xl/workbook.xml", book.String(),
		"xl/_rels/workbook.xml.rels", rels(list...),
		"xl/styles.xml", styles,
		"xl/sharedStrings.xml", s.String())...)
}

func valueWorkbook(rows int) []byte {
	sst := &sharedStrings{}
	var b strings.Builder
	for i := range rows {
		fmt.Fprintf(&b, `<row r="%d">`, i+1)
		for j := range columns {
			ref := column(j) + strconv.Itoa(i+1)
			switch v := value(i, j).(type) {
			case int:
				s := ""
				if j == 6 {
					s = ` s="1"`
				}
				fmt.Fprintf(&b, `<c r="%s"%s><v>%d</v></c>`, ref, s, v)
			case float64:
				fmt.Fprintf(&b, `<c r="%s"><v>%s</v></c>`, ref, strconv.FormatFloat(v, 'g', -1, 64))
			case string:
				fmt.Fprintf(&b, `<c r="%s" t="s"><v>%d</v></c>`, ref, sst.id(v))
			case bool:
				n := 0
				if v {
					n = 1
				}
				fmt.Fprintf(&b, `<c r="%s" t="b"><v>%d</v></c>`, ref, n)
			}
		}
		b.WriteString("</row>")
	}
	return workbook(sst, "Data", b.String())
}

// calcWorkbook has five formulas a row, a lookup table and three totals, with
// no cached values.
func calcWorkbook(rows int) []byte {
	var b, t strings.Builder
	num := func(ref string, v int) { fmt.Fprintf(&b, `<c r="%s"><v>%d</v></c>`, ref, v) }
	f := func(ref, text string) { fmt.Fprintf(&b, `<c r="%s"><f>%s</f></c>`, ref, text) }
	for i := 1; i <= rows; i++ {
		n := strconv.Itoa(i)
		fmt.Fprintf(&b, `<row r="%d">`, i)
		num("A"+n, i)
		num("B"+n, (i-1)%100+1)
		f("C"+n, "A"+n+"*B"+n)
		f("D"+n, fmt.Sprintf("SUM(C%d:C%d)", max(1, i-9), i))
		f("E"+n, `IF(C`+n+`&gt;1000,"big","small")`)
		f("F"+n, "VLOOKUP(B"+n+",Table!$A$1:$B$100,2,FALSE)")
		f("G"+n, "ROUND(F"+n+"*C"+n+"/7,2)")
		if i == 1 {
			f("H1", fmt.Sprintf("SUM(C1:C%d)", rows))
		}
		if i == 2 {
			f("H2", fmt.Sprintf(`SUMIF(E1:E%d,"big",C1:C%d)`, rows, rows))
		}
		if i == 3 {
			f("H3", fmt.Sprintf("AVERAGE(G1:G%d)", rows))
		}
		b.WriteString("</row>")
	}
	for i := 1; i <= 100; i++ {
		fmt.Fprintf(&t, `<row r="%d"><c r="A%d"><v>%d</v></c><c r="B%d"><v>%d</v></c></row>`, i, i, i, i, i*3)
	}
	return workbook(&sharedStrings{}, "Calc", b.String(), "Table", t.String())
}

// totals gives H1, H2 and H3 of calcWorkbook when the cell A(k) holds a.
func totals(rows, k, a int) (h1, h2, h3 float64) {
	for i := 1; i <= rows; i++ {
		x, b := i, (i-1)%100+1
		if i == k {
			x = a
		}
		c := float64(x * b)
		h1 += c
		if c > 1000 {
			h2 += c
		}
		h3 += math.Round(float64(b*3)*c/7*100) / 100
	}
	return h1, h2, h3 / float64(rows)
}

// xlsWorkbook writes the value sheet as a BIFF8 workbook ([MS-XLS]) in a
// compound file ([MS-CFB]).
func xlsWorkbook(rows int) []byte {
	var out []byte
	le := binary.LittleEndian
	record := func(id int, data []byte) {
		out = le.AppendUint16(out, uint16(id))
		out = le.AppendUint16(out, uint16(len(data)))
		out = append(out, data...)
	}
	words := func(v ...int) []byte {
		var b []byte
		for _, x := range v {
			b = le.AppendUint16(b, uint16(x))
		}
		return b
	}
	bof := func(kind int) { record(0x809, words(0x0600, kind, 0x0DBB, 0x07CC, 0, 0, 0x0006, 0)) }
	name := func(s string) []byte { return append([]byte{byte(len(s)), 0}, s...) }

	sst := &sharedStrings{}
	var sheet []byte
	{
		bof(0x0010)
		dim := le.AppendUint32(le.AppendUint32(nil, 0), uint32(rows))
		record(0x200, append(dim, words(0, columns, 0)...))
		for first := 0; first < rows; first += 32 {
			last := min(first+32, rows)
			for i := first; i < last; i++ {
				record(0x208, words(i, 0, columns, 255, 0, 0, 0x0100, 15))
			}
			for i := first; i < last; i++ {
				for j := range columns {
					xf := 15
					if j == 6 {
						xf = 16
					}
					cell := words(i, j, xf)
					number := func(v float64) { record(0x203, le.AppendUint64(cell, math.Float64bits(v))) }
					switch v := value(i, j).(type) {
					case int:
						record(0x27E, le.AppendUint32(cell, uint32(v)<<2|2))
					case float64:
						number(v)
					case string:
						record(0xFD, le.AppendUint32(cell, uint32(sst.id(v))))
					case bool:
						n := byte(0)
						if v {
							n = 1
						}
						record(0x205, append(cell, n, 0))
					}
				}
			}
		}
		record(0x0A, nil)
		sheet, out = out, nil
	}

	bof(0x0005)
	record(0x42, words(1200))
	record(0x3D, words(0, 0, 20000, 10000, 0x38, 0, 0, 1, 600))
	for range 5 {
		font := append(words(220, 0, 0x7FFF, 400, 0, 0, 0), byte(len("Arial")), 0)
		record(0x31, append(font, "Arial"...))
	}
	for i := range 15 {
		parent := 0xFFF5 // a style format
		record(0xE0, words(0, 0, parent, 0x20, 0, 0, 0, 0, 0, 0x20C0))
		_ = i
	}
	record(0xE0, words(0, 0, 0x0001, 0x20, 0, 0, 0, 0, 0, 0x20C0))
	record(0xE0, words(0, 14, 0x0001, 0x20, 0x0400, 0, 0, 0, 0, 0x20C0))
	record(0x293, []byte{0, 0x80, 0, 0xFF})
	boundsheet := len(out) + 4
	record(0x85, append([]byte{0, 0, 0, 0, 0, 0}, name("Data")...))

	// The shared string table, carried on into CONTINUE records between
	// strings ([MS-XLS] 2.4.265).
	table := le.AppendUint32(le.AppendUint32(nil, uint32(len(sst.list))), uint32(len(sst.list)))
	id := 0xFC
	for _, s := range sst.list {
		u := utf16.Encode([]rune(s))
		if len(table)+3+len(u) > 8224 {
			record(id, table)
			id, table = 0x3C, nil
		}
		table = append(le.AppendUint16(table, uint16(len(u))), 0)
		for _, c := range u {
			table = append(table, byte(c))
		}
	}
	record(id, table)
	record(0x0A, nil)
	le.PutUint32(out[boundsheet:], uint32(len(out)))
	return compoundFile("Workbook", append(out, sheet...))
}

// compoundFile is a version 3 compound file with one stream.
func compoundFile(name string, data []byte) []byte {
	const sector, end, free, fatSector = 512, 0xFFFFFFFE, 0xFFFFFFFF, 0xFFFFFFFD
	size := len(data)
	data = append(data, make([]byte, (sector-size%sector)%sector)...)
	n := len(data) / sector
	fats := 1
	for fats*128 < n+1+fats {
		fats++
	}
	// The order in the file: the stream, the directory, the FAT.
	fat := make([]uint32, fats*128)
	for i := range fat {
		fat[i] = free
	}
	for i := range n {
		fat[i] = uint32(i + 1)
	}
	fat[n-1], fat[n] = end, end
	for i := range fats {
		fat[n+1+i] = fatSector
	}
	le := binary.LittleEndian
	h := make([]byte, sector)
	copy(h, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1})
	le.PutUint16(h[24:], 0x3E)
	le.PutUint16(h[26:], 3)
	le.PutUint16(h[28:], 0xFFFE)
	le.PutUint16(h[30:], 9)
	le.PutUint16(h[32:], 6)
	le.PutUint32(h[44:], uint32(fats))
	le.PutUint32(h[48:], uint32(n))
	le.PutUint32(h[56:], 4096)
	le.PutUint32(h[60:], end)
	le.PutUint32(h[68:], end)
	for i := range 109 {
		v := uint32(free)
		if i < fats {
			v = uint32(n + 1 + i)
		}
		le.PutUint32(h[76+4*i:], v)
	}
	dir := make([]byte, sector)
	entry := func(i int, name string, kind byte, child, start uint32, size int) {
		e := dir[128*i:]
		u := utf16.Encode([]rune(name))
		for k, c := range u {
			le.PutUint16(e[2*k:], c)
		}
		if name != "" {
			le.PutUint16(e[64:], uint16(2*len(u)+2))
		}
		e[66], e[67] = kind, 1
		le.PutUint32(e[68:], free)
		le.PutUint32(e[72:], free)
		le.PutUint32(e[76:], child)
		le.PutUint32(e[116:], start)
		le.PutUint32(e[120:], uint32(size))
	}
	entry(0, "Root Entry", 5, 1, end, 0)
	entry(1, name, 2, free, 0, size)
	entry(2, "", 0, free, 0, 0)
	entry(3, "", 0, free, 0, 0)
	out := append(h, data...)
	out = append(out, dir...)
	for _, v := range fat {
		out = le.AppendUint32(out, v)
	}
	return out
}

func wordPackage(body string) []byte {
	const styles = header + `<w:styles xmlns:w="` + wordNS + `"><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Liberation Serif" w:hAnsi="Liberation Serif" w:cs="Liberation Serif"/><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style><w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:b/><w:sz w:val="32"/></w:rPr></w:style></w:styles>`
	return zipped(
		"[Content_Types].xml", contentTypes("/word/document.xml", "wordprocessingml.document.main", "/word/styles.xml", "wordprocessingml.styles"),
		"_rels/.rels", rels("officeDocument", "word/document.xml"),
		"word/_rels/document.xml.rels", rels("styles", "styles.xml"),
		"word/styles.xml", styles,
		"word/document.xml", header+`<w:document xmlns:w="`+wordNS+`" xmlns:r="`+relNS+`"><w:body>`+body+`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="708" w:footer="708" w:gutter="0"/></w:sectPr></w:body></w:document>`)
}

func run(text string) string { return `<w:r><w:t xml:space="preserve">` + text + `</w:t></w:r>` }

func wordDocument() []byte {
	var b strings.Builder
	for i := range paragraphs {
		if i%20 == 0 {
			fmt.Fprintf(&b, `<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr>%s</w:p>`, run(fmt.Sprintf("Section %d", i/20+1)))
		}
		fmt.Fprintf(&b, `<w:p>%s<w:r><w:rPr><w:b/></w:rPr><w:t>marker-%d</w:t></w:r>%s</w:p>`,
			run(fmt.Sprintf("Paragraph %d. The quick brown fox jumps over the lazy dog. ", i)), i,
			run(" Pack my box with five dozen liquor jugs, and judge the sphinx of black quartz."))
		if i%200 == 199 {
			b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/></w:tblPr><w:tblGrid><w:gridCol w:w="2200"/><w:gridCol w:w="2200"/><w:gridCol w:w="2200"/><w:gridCol w:w="2200"/></w:tblGrid>`)
			for r := range 5 {
				b.WriteString("<w:tr>")
				for c := range 4 {
					b.WriteString(`<w:tc><w:tcPr><w:tcW w:w="2200" w:type="dxa"/></w:tcPr><w:p>` + run(fmt.Sprintf("Cell %d.%d", r, c)) + `</w:p></w:tc>`)
				}
				b.WriteString("</w:tr>")
			}
			b.WriteString("</w:tbl>")
		}
	}
	return wordPackage(b.String())
}

const templateKeys, templateParagraphs = 20, 200

// templateDocument has a placeholder for each of three values a paragraph,
// written open+key+close.
func templateDocument(open, close string) []byte {
	var b strings.Builder
	for i := range templateParagraphs {
		key := func(k int) string { return open + "k" + strconv.Itoa((i+k)%templateKeys) + close }
		b.WriteString(`<w:p>` + run("Dear "+key(0)+", your order "+key(1)+" of "+key(2)+" is ready.") + `</w:p>`)
	}
	return wordPackage(b.String())
}

func templateData() map[string]any {
	m := map[string]any{}
	for k := range templateKeys {
		m["k"+strconv.Itoa(k)] = fmt.Sprintf("value-%d", k)
	}
	return m
}

func markdownText() []byte {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "## Section %d\n\nSome *emphasis*, some **strong** text, `code` and a [link](https://example.com/%d).\nA second line of the same paragraph.\n\n", i, i)
		b.WriteString("- one\n- two with *stress*\n  - nested\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```\ncode block\n```\n\n> quoted\n\n")
	}
	fmt.Fprintf(&b, "marker-end\n")
	return []byte(b.String())
}

// flatDeck is a presentation in flat ODF, from which LibreOffice makes the
// .pptx and .ppt under testdata.
func flatDeck(slides int) []byte {
	var b strings.Builder
	b.WriteString(header + `<office:document xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:presentation="urn:oasis:names:tc:opendocument:xmlns:presentation:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.presentation"><office:body><office:presentation>`)
	for i := range slides {
		fmt.Fprintf(&b, `<draw:page draw:name="s%d" draw:master-page-name="Default"><draw:frame presentation:class="title" svg:x="2cm" svg:y="1cm" svg:width="24cm" svg:height="3cm"><draw:text-box><text:p>Slide title %d</text:p></draw:text-box></draw:frame><draw:frame presentation:class="outline" svg:x="2cm" svg:y="5cm" svg:width="24cm" svg:height="10cm"><draw:text-box>`, i, i)
		for k := range 6 {
			fmt.Fprintf(&b, `<text:p>Point %d of slide %d, marker-%d, with enough words to wrap on to a second line of the box.</text:p>`, k, i, i)
		}
		b.WriteString(`</draw:text-box></draw:frame></draw:page>`)
	}
	b.WriteString(`</office:presentation></office:body></office:document>`)
	return []byte(b.String())
}

var cache sync.Map

// cached makes each input once in a process.
func cached(name string, build func() []byte) []byte {
	f, _ := cache.LoadOrStore(name, sync.OnceValue(build))
	return f.(func() []byte)()
}
