# Presentations

Package `presentation` reads, edits and writes PowerPoint presentations. A slide
inherits from its layout, the layout from its master, and the master from the
presentation.

## A new presentation

```go
deck := presentation.New()
slide, err := deck.AddSlide(deck.Layout("Title and Content"))
if err != nil {
	return err
}
if err := slide.SetTitle("Results"); err != nil {
	return err
}
if err := slide.SetNotesText("Thank the team."); err != nil {
	return err
}
table, err := slide.AddTable(2, 2, presentation.Rect{X: 838200, Y: 3000000, Width: 4000000, Height: 800000})
if err != nil {
	return err
}
cells, _ := table.Table()
cells.Cell(0, 0).SetText("Region")
cells.Cell(0, 1).SetText("Sales")
if err := deck.SaveFile("results.pptx"); err != nil {
	return err
}
```

Positions and sizes are in EMUs: 914,400 to the inch, 12,700 to the point.

The layouts of `presentation.New` are "Title Slide", "Title and Content",
"Section Header", "Two Content", "Title Only" and "Blank". A file has its own.

## Reading

```go
deck, err := presentation.OpenFile("deck.pptx")
if err != nil {
	return err
}
defer deck.Close()
for slide := range deck.Slides() {
	fmt.Println(slide.Index()+1, slide.Title())
	for shape := range slide.Shapes() {
		fmt.Println(shape.Name(), shape.Text())
	}
	fmt.Println(slide.NotesText())
}
```

`Shapes` gives the shapes of the slide itself, with groups as one shape;
`AllShapes` walks into groups. What a shape does not state it inherits: use
`Slide.Resolve` to get positions, text properties and backgrounds as they apply.

## Editing slides

`AddSlide`, `InsertSlide`, `CopySlide`, `MoveSlide`, `RemoveSlide` and
`ImportSlide` work on whole slides; `ExtractSlides` and `SplitEvery` make new
presentations from them. Text is replaced with `Replace`.
