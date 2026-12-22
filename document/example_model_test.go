package document_test

import (
	"fmt"

	"recursiveai.org/go/onedocument/document"
)

func ExampleSection_SetLineNumbering() {
	d := document.New()
	sections, _ := d.Sections()
	s := sections[0]
	_ = s.SetLineNumbering(document.LineNumbering{CountBy: 5})
	_ = s.SetPageBorders(document.PageBorders{Top: document.Border{Style: "single", Width: 4}, OffsetFrom: "page"})
	_ = s.SetDocumentGrid("lines", 360, 0)
	setup := s.Setup()
	n, _ := setup.LineNumbering.Get()
	fmt.Println(n.CountBy, n.Start, n.Restart, setup.Borders.Top.Style, setup.HasGrid, setup.LinePitch)
	// Output: 5 1 newPage single true 360
}

func ExampleSection_SetTextDirection() {
	d := document.New()
	sections, _ := d.Sections()
	_ = sections[0].SetTextDirection("tbRl")
	_ = sections[0].SetRightToLeft(true)
	_ = sections[0].SetPageNumberFormat("lowerRoman")
	p := sections[0].Setup()
	fmt.Println(p.TextDirection, p.RightToLeft, p.PageNumberFormat)
	// Output: tbRl true lowerRoman
}

func ExampleTable_Format_floating() {
	d := document.New()
	body, _ := d.Body()
	table, _ := body.AddTable([][]string{{"a"}})
	_ = table.SetFormat(document.TableProperties{
		Position: document.Set(document.TablePosition{HorizontalAnchor: "page", VerticalAnchor: "text", X: 1440, YAlign: "top"}),
	})
	position, floating := table.Format().Position.Get()
	fmt.Println(floating, position.X, position.YAlign)
	// Output: true 1440 top
}

func ExampleRow_Deleted() {
	d := document.New()
	body, _ := d.Body()
	table, _ := body.AddTable([][]string{{"a"}})
	row, _ := table.Row(0)
	fmt.Println(row.Inserted(), row.Deleted())
	// Output: false false
}

func ExampleDocument_TextBoxes() {
	boxes, _ := document.New().TextBoxes()
	fmt.Println(len(boxes))
	// Output: 0
}

func ExampleStyles_Latent() {
	d := document.New()
	_ = d.Styles().SetLatent(document.LatentStyle{Name: "Title", QFormat: document.Set(true), UIPriority: document.Set(10)})
	for _, l := range d.Styles().Latent().Exceptions {
		if l.Name == "Title" {
			priority, _ := l.UIPriority.Get()
			fmt.Println(l.Name, priority, l.QFormat.Or(false))
		}
	}
	// Output: Title 10 true
}

func ExampleRun_Origin() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("")
	run, _ := p.AddRun("x")
	_ = run.SetFormat(document.RunProperties{Bold: document.Set(true)})
	bold, _ := run.Origin("Bold")
	italic, _ := run.Origin("Italic")
	_, err := run.Origin("Colour")
	fmt.Println(bold.Source, italic.Source == document.NoSource, err != nil)
	// Output: direct true true
}

func ExampleParagraph_Origin() {
	d := document.New()
	_, _ = d.Styles().AddBuiltIn("heading 1")
	body, _ := d.Body()
	p, _ := body.AddParagraph("x")
	_ = p.SetStyle("heading 1")
	origin, _ := p.Origin("OutlineLevel")
	fmt.Println(origin.Source, origin.StyleID)
	// Output: paragraphStyle Heading1
}

func ExampleSection_BlankPageBefore() {
	d := document.New()
	body, _ := d.Body()
	p, _ := body.AddParagraph("first")
	_ = p.EndSection()
	sections, _ := d.Sections()
	_ = sections[1].SetType(document.OddPage)
	fmt.Println(sections[1].BlankPageBefore(2, 2), sections[1].BlankPageBefore(3, 3))
	// Output: true false
}
