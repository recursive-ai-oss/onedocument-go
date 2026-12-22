package presentation_test

import (
	"bytes"
	"fmt"
	"slices"

	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/presentation"
)

func newDeck() *presentation.Presentation {
	p, err := presentation.New()
	if err != nil {
		panic(err)
	}
	if _, err := p.AddSlide(p.Layout("Title and Content")); err != nil {
		panic(err)
	}
	return p
}

func ExampleNew() {
	p, _ := presentation.New()
	for m := range p.Masters() {
		for l := range m.Layouts() {
			fmt.Println(l.Name())
		}
	}
	// Output:
	// Title Slide
	// Title and Content
	// Section Header
	// Two Content
	// Title Only
	// Blank
}

func ExampleOpenBytes() {
	var file bytes.Buffer
	newDeck().WriteTo(&file)

	p, err := presentation.OpenBytes(file.Bytes())
	if err != nil {
		fmt.Println(err)
		return
	}
	defer p.Close()
	fmt.Println(p.Format(), p.SlideCount(), p.SlideSize())
	// Output: pptx 1 {12192000 6858000}
}

func ExamplePresentation_AddSlide() {
	p, _ := presentation.New()
	s, _ := p.AddSlide(p.Layout("Title Slide"))
	for sh := range s.Shapes() {
		ph, _ := sh.Placeholder()
		fmt.Println(sh.Name(), ph.Type, "from", sh.Parent().Name())
	}
	// Output:
	// Title 1 ctrTitle from Title 1
	// Subtitle 2 subTitle from Subtitle 2
}

func ExampleShape_Chain() {
	p := newDeck()
	for sh := range p.Slide(0).Shapes() {
		fmt.Println(sh.Name(), len(sh.Chain()))
	}
	// Output:
	// Title 1 3
	// Content Placeholder 2 3
}

func ExampleSlide_SetNotesText() {
	p := newDeck()
	s := p.Slide(0)
	s.SetNotesText("Thank the team.")
	fmt.Println(s.NotesText())
	// Output: Thank the team.
}

func ExamplePresentation_WriteText() {
	p := newDeck()
	p.Slide(0).SetNotesText("Thank the team.")
	text, _ := p.ExtractText()
	fmt.Print(text)
	// Output: Thank the team.
}

func ExamplePresentation_CopySlide() {
	p := newDeck()
	c, _ := p.CopySlide(p.Slide(0))
	p.MoveSlide(c, 0)
	fmt.Println(p.SlideCount(), c.Index(), c.ID())
	p.RemoveSlide(c)
	fmt.Println(p.SlideCount(), c.Index())
	// Output:
	// 2 0 257
	// 1 -1
}

func ExamplePresentation_ImportSlide() {
	from, to := newDeck(), newDeck()
	s, _ := to.ImportSlide(from.Slide(0), nil)
	fmt.Println(to.SlideCount(), s.Layout().Name())
	// Output: 2 Title and Content
}

func ExamplePresentation_AddSection() {
	p := newDeck()
	p.AddSlide(p.Layout("Blank"))
	p.AddSection("Appendix", p.Slide(1))
	for s := range p.Sections() {
		fmt.Println(s.Name(), len(s.Slides()))
	}
	// Output:
	// Default Section 1
	// Appendix 1
}

func ExampleSlide_SetFooters() {
	p := newDeck()
	s := p.Slide(0)
	s.SetFooters(presentation.Footers{ShowFooter: true, Footer: "Confidential", ShowSlideNumber: true})
	f := s.Footers()
	fmt.Println(f.Footer, f.ShowSlideNumber, f.ShowDate)
	// Output: Confidential true false
}

func ExampleShape_SetLink() {
	p := newDeck()
	for sh := range p.Slide(0).Shapes() {
		sh.SetLink(presentation.Link{URL: "https://example.org/"})
		break
	}
	for l := range p.Slide(0).Hyperlinks() {
		fmt.Println(l.Shape.Name(), l.URL)
	}
	// Output: Title 1 https://example.org/
}

func ExampleSlide_AddComment() {
	p := newDeck()
	s := p.Slide(0)
	s.AddComment(presentation.Comment{Author: "Ada Lovelace", Text: "Check the figures."})
	for _, c := range s.Comments() {
		fmt.Println(c.Initials+":", c.Text)
	}
	// Output: AL: Check the figures.
}

func ExampleSlide_SetHidden() {
	p := newDeck()
	p.Slide(0).SetHidden(true)
	fmt.Println(p.Slide(0).Hidden())
	// Output: true
}

func ExamplePresentation_SetFormat() {
	p := newDeck()
	p.SetFormat(format.PPSX)
	fmt.Println(p.Format())
	// Output: ppsx
}

func ExampleSlide_AddTextBox() {
	p := newDeck()
	s := p.Slide(0)
	sh, _ := s.AddTextBox(presentation.Rect{X: 914400, Y: 914400, Width: 3657600, Height: 457200}, "First\nSecond")
	fmt.Printf("%s %q\n", sh.Name(), sh.Text())
	// Output: TextBox 3 "First\nSecond"
}

func ExampleSlide_AddShape() {
	p := newDeck()
	s := p.Slide(0)
	sh, _ := s.AddShape("ellipse", presentation.Rect{Width: 914400, Height: 914400})
	sh.SetText("Go")
	look := s.Resolve().Shape(sh)
	fill, _ := look.Fill.Color.Resolve(drawing.ColorContext{})
	fmt.Println(sh.Text(), fill.R, fill.G, fill.B)
	// Output: Go 68 114 196
}

func ExampleSlide_AddPicture() {
	p := newDeck()
	s := p.Slide(0)
	png := []byte("\x89PNG\r\n\x1a\n...") // the bytes of a picture file
	sh, _ := s.AddPicture(png, presentation.Rect{Width: 914400, Height: 914400})
	sh.SetAltText("Company logo", "")
	fmt.Println(sh.Kind(), sh.Picture().ContentType())
	// Output: picture image/png
}

func ExampleSlide_AddTable() {
	p := newDeck()
	sh, _ := p.Slide(0).AddTable(2, 2, presentation.Rect{Width: 4000000, Height: 800000})
	table, _ := sh.Table()
	table.Cell(0, 0).SetText("Region")
	table.Cell(0, 1).SetText("Sales")
	table.InsertRow(2)
	fmt.Printf("%d x %d: %q\n", table.Rows(), table.Columns(), sh.Text())
	// Output: 3 x 2: "Region\tSales\n\t\n\t"
}

func ExampleTable_Merge() {
	p := newDeck()
	sh, _ := p.Slide(0).AddTable(2, 2, presentation.Rect{Width: 4000000, Height: 800000})
	table, _ := sh.Table()
	table.Merge(0, 0, 1, 2)
	rows, columns := table.Cell(0, 0).Span()
	fmt.Println(rows, columns)
	// Output: 1 2
}

func ExampleSlide_Resolve() {
	p := newDeck()
	s := p.Slide(0)
	title := slices.Collect(s.Shapes())[0]
	title.SetText("Results")

	r := s.Resolve()
	at := r.Shape(title).Transform.Offset.Value
	text, _ := r.Text(title)
	run := text.Paragraphs[0].Runs[0]
	fmt.Println(at.X, at.Y)
	fmt.Println(run.Text, run.Properties.Size.Value.Points(), run.Properties.Latin.Value.Typeface)
	// Output:
	// 838200 365125
	// Results 44 Calibri Light
}

func ExampleShape_SetBounds() {
	p := newDeck()
	title := slices.Collect(p.Slide(0).Shapes())[0]
	title.SetBounds(presentation.Rect{X: 100, Y: 200, Width: 300, Height: 400})
	at, _ := title.Transform()
	fmt.Println(at.Offset.Value, at.Extent.Value)
	// Output: {100 200} {300 400}
}

func ExampleSlide_SetBackground() {
	p := newDeck()
	s := p.Slide(0)
	s.SetBackground(drawing.Solid(drawing.ThemeColorRef("accent1")))
	fill, _ := s.Resolve().Background()
	c, _ := fill.Color.Resolve(drawing.ColorContext{})
	fmt.Println(c.R, c.G, c.B)
	// Output: 68 114 196
}

func ExamplePresentation_Properties() {
	p := newDeck()
	props, _ := p.Properties()
	props.Set(docprops.Title, "Quarterly results")
	title, _ := props.Get(docprops.Title)
	fmt.Println(title)
	// Output: Quarterly results
}
