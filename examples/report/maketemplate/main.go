// Command maketemplate writes the input files of the report example: the Word
// template invoice.docx and the order lines in order.xlsx. Run it in the
// directory of the example:
//
//	go run ./maketemplate
//
// The template is an ordinary document that could as well have been made in
// Word: named styles, theme colours and fonts, a numbered list, a table whose
// middle row holds the tags of a loop, and a chart whose data, behind "Edit
// data", holds the same loop.
package main

import (
	"bytes"
	"fmt"
	"log"
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// The fonts are free ones (SIL Open Font License), named here and not embedded.
const (
	textFont    = "Liberation Sans"
	headingFont = "Liberation Serif"
)

// The theme: a deep green, a warm ochre and a near-black.
var colours = map[drawing.ThemeSlot]drawing.RGB{
	drawing.Dark2:   {R: 0x22, G: 0x2B, B: 0x27},
	drawing.Light2:  {R: 0xF2, G: 0xF4, B: 0xF1},
	drawing.Accent1: {R: 0x1F, G: 0x5C, B: 0x4A},
	drawing.Accent2: {R: 0xC9, G: 0x8A, B: 0x2D},
}

func colour(slot drawing.ThemeSlot, name string) document.ColorRef {
	// The value is what a reader without themes shows.
	return document.ColorRef{Value: document.Color(colours[slot].Hex()), Theme: name}
}

var (
	green = colour(drawing.Accent1, "accent1")
	ochre = colour(drawing.Accent2, "accent2")
	pale  = colour(drawing.Light2, "background2")
	grey  = document.RGBColor("5F6B66")
	white = document.ColorRef{Value: "FFFFFF", Theme: "background1"}
)

// The lines of the order. Their names are the header of order.xlsx.
type line struct {
	Item     string
	Quantity int
	Price    float64
}

var lines = []line{
	{"Recycled exercise books, A4", 240, 0.85},
	{"Graphite pencils, box of 72", 12, 14.50},
	{"Poster paint, 1 litre", 36, 3.20},
	{"Glue sticks, pack of 30", 10, 11.75},
	{"Sugar paper, assorted, A3", 25, 6.40},
}

func main() {
	if err := spreadsheet.WriteFile("order.xlsx", lines); err != nil {
		log.Fatal(err)
	}
	if err := writeTemplate("invoice.docx"); err != nil {
		log.Fatal(err)
	}
}

// builder stops at the first error, which keeps the page below readable.
type builder struct {
	doc  *document.Document
	body *document.Story
	err  error
}

func (b *builder) check(err error) {
	if b.err == nil {
		b.err = err
	}
}

// add appends a paragraph in a style.
func (b *builder) add(s *document.Story, style, text string) document.Paragraph {
	p, err := s.AddParagraph(text)
	b.check(err)
	b.check(p.SetStyle(style))
	return p
}

func writeTemplate(path string) error {
	b := &builder{doc: document.New()}
	var err error
	if b.body, err = b.doc.Body(); err != nil {
		return err
	}
	b.theme()
	b.styles()
	sections, err := b.doc.Sections()
	if err != nil {
		return err
	}
	page := sections[0]
	// A4 with 2 cm at the sides.
	b.check(page.SetPageSize(11906, 16838))
	b.check(page.SetMargins(document.PageMargins{Top: 1900, Right: 1134, Bottom: 1134, Left: 1134, Header: 624, Footer: 510}))

	// The letterhead.
	header, err := page.AddHeader(document.DefaultHeader)
	if err != nil {
		return err
	}
	name, _ := header.Paragraph(0)
	b.check(name.SetText("Quillmoss Paper Works"))
	b.check(name.SetStyle("Letterhead"))
	b.add(header, "Letterhead Address", "12 Sample Lane  ·  Exampleton EX1 2AB  ·  orders@quillmoss.example")
	footer, err := page.AddFooter(document.DefaultHeader)
	if err != nil {
		return err
	}
	foot, _ := footer.Paragraph(0)
	b.check(foot.SetText("Thank you for your order.\tPage "))
	b.check(foot.SetStyle("Footer"))
	_, err = foot.AddSimpleField("PAGE", "1")
	b.check(err)

	// The body starts with the one paragraph of a new document.
	title, _ := b.body.Paragraph(0)
	b.check(title.SetText("Invoice {{ number }}"))
	b.check(title.SetStyle("Title"))
	b.add(b.body, "Subtitle", `Issued {{ TEXT(date, "d mmmm yyyy") }}  ·  due {{ TEXT(date + 30, "d mmmm yyyy") }}`)
	b.add(b.body, "Label", "BILLED TO")
	b.add(b.body, "No Spacing", "{{ customer }}")
	b.add(b.body, "No Spacing", "{{ address }}")
	b.add(b.body, "No Spacing", "")
	b.items()
	b.add(b.body, "Heading1", "Where the money goes")
	chart := b.add(b.body, "No Spacing", "")
	b.add(b.body, "Heading1", "How to pay")
	list, err := b.doc.Numbering().AddList(document.NumberedList())
	b.check(err)
	for _, step := range []string{
		"Pay by bank transfer to Quillmoss Paper Works, account 00000000.",
		"Quote {{ number }} as the reference.",
		"Tell us within 14 days if anything arrived damaged.",
	} {
		b.check(b.add(b.body, "ListParagraph", step).SetList(list, 0))
	}
	if b.err != nil {
		return b.err
	}
	return b.save(path, chart)
}

func (b *builder) theme() {
	part := b.doc.Package().Part("/word/theme/theme1.xml")
	data, err := part.Data()
	if err != nil {
		b.check(err)
		return
	}
	xml, err := markup.Parse(data)
	if err != nil {
		b.check(err)
		return
	}
	theme, err := drawing.ParseTheme(xml)
	if err != nil {
		b.check(err)
		return
	}
	for slot, rgb := range colours {
		b.check(theme.SetColor(slot, drawing.SRGB(rgb)))
	}
	none := drawing.TextFont{}
	heading := drawing.TextFont{Typeface: headingFont}
	b.check(theme.SetFonts(true, heading, none, heading))
	text := drawing.TextFont{Typeface: textFont}
	b.check(theme.SetFonts(false, text, none, text))
	part.SetData(xml.Bytes())
}

func (b *builder) styles() {
	styles := b.doc.Styles()
	major := document.Font{Theme: document.Set("majorHAnsi")}
	run := func(size float64, c document.ColorRef) document.RunProperties {
		return document.RunProperties{Size: document.Set(document.HalfPointsFromPoints(size)), Color: document.Set(c)}
	}
	heading := func(size float64, c document.ColorRef) document.RunProperties {
		r := run(size, c)
		r.ASCII, r.HighANSI = major, major
		return r
	}
	space := func(before, after document.Twips) document.ParagraphProperties {
		return document.ParagraphProperties{SpaceBefore: document.Set(before), SpaceAfter: document.Set(after)}
	}
	_, normal := styles.Defaults()
	normal.Size = document.Set(document.HalfPoints(21))
	b.check(styles.SetDefaults(space(0, 120), normal))

	for _, name := range []string{"Title", "Subtitle", "heading 1", "List Paragraph", "footer"} {
		_, err := styles.AddBuiltIn(name)
		b.check(err)
	}
	change := func(id string, p document.ParagraphProperties, r document.RunProperties) {
		style, ok := styles.ByID(id)
		if !ok {
			b.check(fmt.Errorf("no style %s", id))
			return
		}
		b.check(style.SetParagraphProperties(p))
		b.check(style.SetRunProperties(r))
	}
	change("Title", space(0, 40), heading(26, green))
	subtitle := run(10.5, grey)
	subtitle.Spacing = document.Set(document.Twips(0))
	change("Subtitle", space(0, 280), subtitle)
	h := space(360, 160)
	h.KeepNext, h.OutlineLevel = document.Set(true), document.Set(0)
	change("Heading1", h, heading(14, green))
	// The built-in style's tab stops are for a narrower page.
	footer := document.ParagraphProperties{Tabs: []document.TabStop{
		{Position: 4680, Alignment: "clear"}, {Position: 9360, Alignment: "clear"}, {Position: 9638, Alignment: "right"}}}
	change("Footer", footer, run(9, grey))

	add := func(id, name string, p document.ParagraphProperties, r document.RunProperties) {
		_, err := styles.Add(document.StyleDefinition{ID: id, Name: name, Type: document.ParagraphStyle, BasedOn: "Normal", Paragraph: p, Run: r})
		b.check(err)
	}
	add("LetterheadName", "Letterhead", space(0, 20), heading(20, green))
	address := space(0, 0)
	address.Borders.Bottom = document.Set(document.Border{Style: "single", Width: 18, Space: 8, Color: ochre})
	add("LetterheadAddress", "Letterhead Address", address, run(9, grey))
	label := run(8.5, ochre)
	label.Bold, label.Spacing = document.Set(true), document.Set(document.Twips(15))
	add("Label", "Label", space(0, 40), label)
	add("NoSpacing", "No Spacing", space(0, 0), document.RunProperties{})
	add("TableText", "Table Text", space(0, 0), run(10, document.RGBColor("222B27")))
}

// The widths of the columns, in twentieths of a point; they fill the page.
var widths = []document.Twips{4838, 1200, 1600, 2000}

// items adds the table of the order. The row that holds the loop is repeated
// for every line.
func (b *builder) items() {
	table, err := b.body.AddTable([][]string{
		{"Item", "Quantity", "Unit price", "Amount (EUR)"},
		{
			"{% for l in lines %}{{ l.item }}",
			"{{ l.quantity }}",
			`{{ TEXT(l.price, "#,##0.00") }}`,
			`{{ TEXT(l.quantity * l.price, "#,##0.00") }}{% endfor %}`,
		},
		{"", "", "Subtotal", `{{ TEXT(SUM(lines.quantity * lines.price), "#,##0.00") }}`},
		{"", "", "VAT 20%", `{{ TEXT(ROUND(SUM(lines.quantity * lines.price) * 0.2, 2), "#,##0.00") }}`},
		{"", "", "Total due", `{{ TEXT(ROUND(SUM(lines.quantity * lines.price) * 1.2, 2), "#,##0.00") }}`},
	})
	if err != nil {
		b.check(err)
		return
	}
	var grid strings.Builder
	total := document.Twips(0)
	for _, w := range widths {
		fmt.Fprintf(&grid, `<w:gridCol w:w="%d"/>`, w)
		total += w
	}
	ns := table.Node().NamespaceURI()
	_, err = table.Node().Child(ns, "tblGrid").ReplaceXML("<w:tblGrid>" + grid.String() + "</w:tblGrid>")
	b.check(err)
	none := document.Set(document.Border{Style: "nil"})
	rule := document.Set(document.Border{Style: "single", Width: 4, Color: document.RGBColor("D5DBD7")})
	b.check(table.SetFormat(document.TableProperties{
		Width:       document.Set(document.Width{Type: "dxa", Value: int(total)}),
		FixedLayout: document.Set(true),
		Borders: document.TableBorders{Top: none, Left: none, Right: none, InsideVertical: none,
			Bottom: rule, InsideHorizontal: rule},
	}))
	for c := range table.Logical().Cells() {
		format := document.CellProperties{
			Width:         document.Set(document.Width{Type: "dxa", Value: int(widths[c.Column])}),
			VerticalAlign: document.Set("center"),
			Margins: document.Margins{
				Top:    document.Set(document.Twips(80)),
				Bottom: document.Set(document.Twips(80)),
			},
		}
		var text document.RunProperties
		switch {
		case c.Row == 0:
			format.Shading = document.Set(document.Shading{Pattern: "clear", Fill: green})
			text = document.RunProperties{Bold: document.Set(true), Color: document.Set(white)}
		case c.Row == 4 && c.Column >= 2:
			format.Shading = document.Set(document.Shading{Pattern: "clear", Fill: pale})
			text = document.RunProperties{Bold: document.Set(true), Color: document.Set(green)}
		}
		b.check(c.SetFormat(format))
		for p := range c.Paragraphs() {
			b.check(p.SetStyle("TableText"))
			if c.Column > 0 {
				b.check(p.SetFormat(document.ParagraphProperties{Alignment: document.Set(document.AlignEnd)}))
			}
			for r := range p.Runs() {
				b.check(r.SetFormat(text))
			}
		}
	}
	if header, ok := table.Row(0); ok {
		b.check(header.SetFormat(document.RowProperties{Header: document.Set(true)}))
	}
}

// save writes the document with its chart, which package document has no
// method for: the chart and its workbook are added as parts, and the drawing
// that shows it as markup.
func (b *builder) save(path string, at document.Paragraph) error {
	if err := b.doc.Commit(); err != nil {
		return err
	}
	book, err := chartData()
	if err != nil {
		return err
	}
	pkg := b.doc.Package()
	workbook, err := pkg.Add("/word/embeddings/chart1.xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", book)
	if err != nil {
		return err
	}
	chart, err := pkg.Add("/word/charts/chart1.xml", "application/vnd.openxmlformats-officedocument.drawingml.chart+xml", []byte(chartXML))
	if err != nil {
		return err
	}
	rels, err := chart.Relationships()
	if err != nil {
		return err
	}
	// The chart part names this relationship as rId1.
	rels.Set(opc.Relationship{ID: "rId1", Type: relationship + "package", Target: "../embeddings/" + base(workbook.Name())})
	main, err := pkg.MainPart().Relationships()
	if err != nil {
		return err
	}
	id := main.Add(relationship+"chart", chart).ID
	if _, err := at.Node().AppendXML(fmt.Sprintf(drawingXML, id)); err != nil {
		return err
	}
	return b.doc.SaveFile(path)
}

func base(name string) string { return name[strings.LastIndexByte(name, '/')+1:] }

// chartData is the workbook behind the chart: a header and one row with the
// tags of the loop.
func chartData() ([]byte, error) {
	wb := spreadsheet.New()
	sheet := wb.SheetAt(0)
	if sheet == nil {
		var err error
		if sheet, err = wb.AddSheet("Sheet1"); err != nil {
			return nil, err
		}
	}
	// In a fixed order, so that the file is the same every time.
	for _, cell := range [][2]string{
		{"A1", "Item"}, {"B1", "Amount"},
		{"A2", "{% for l in lines %}{{ l.item }}"}, {"B2", "{{ l.quantity * l.price }}{% endfor %}"},
	} {
		if err := sheet.Cell(cell[0]).SetString(cell[1]); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	_, err := wb.WriteTo(&out)
	return out.Bytes(), err
}
