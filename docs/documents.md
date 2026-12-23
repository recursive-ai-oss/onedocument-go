# Documents

Package `document` reads, edits and writes Word documents. A document is a set
of stories (the body, headers, footers, notes, comments, text boxes); a story
holds paragraphs and tables, and a paragraph holds runs.

## Reading and editing

```go
doc, err := document.OpenFile("report.docx")
if err != nil {
	return err
}
defer doc.Close()
body, err := doc.Body()
if err != nil {
	return err
}
for p := range body.Paragraphs() {
	label, _ := p.ListLabel() // "1." and the like, "" outside a list
	fmt.Println(p.Format().StyleID, label.Text, p.Text())
}
if _, err := doc.Replace(textops.Query{Find: "Draft"}, "Final"); err != nil {
	return err
}
if _, err := body.AddTable([][]string{{"Item", "Price"}, {"Tea", "3"}}); err != nil {
	return err
}
if err := doc.SaveFile("final.docx"); err != nil {
	return err
}
```

- `document.New` has an empty body: the first `AddParagraph` writes the first
  line.
- `body.AddStyledParagraph("Summary", "Heading 1")` writes a heading. Word's
  built-in styles are added as they are named; another name must be a style of
  the document, which `Styles().Add` defines.
- `Table.SetColumnWidth` sets the width of a column of a table, merged cells
  included.
- `ReplaceText(old, new)` replaces a phrase, matching case; `Replace` takes a
  `textops.Query` for whole words, any case or regular expressions.
- `Paragraph`, `Run` and `Table` are views over the file's XML. Editing through
  one changes only what it must.
- A `textops.Query` ignores case unless `Query.MatchCase` is set, and never crosses a
  paragraph.
- Formatting has two faces: what an object states itself (`RunProperties`,
  `ParagraphProperties`) and what results from styles, lists and defaults
  (`RunFormat`, `ParagraphFormat`).

## Tracked changes

`Track` makes edits as revisions; `Revisions` lists those of a file, and they
can be accepted or rejected one by one or all at once.

```go
doc := document.New()
body, err := doc.Body()
if err != nil {
	return err
}
p, err := body.AddParagraph("Hello old world")
if err != nil {
	return err
}
track, err := doc.Track("Ann")
if err != nil {
	return err
}
if err := track.ReplaceText(p, 6, 3, "new"); err != nil {
	return err
}
revisions, err := doc.Revisions()
if err != nil {
	return err
}
for _, r := range revisions {
	fmt.Println(r.Kind, r.Text(), r.Author)
}
if err := doc.AcceptAll(); err != nil {
	return err
}
fmt.Println(p.Text())
```

The date of a revision is left out unless `document.TrackDate` gives one: the
library does not read the clock into your files.

## Fields

A field, such as a page number or a table of contents, shows the result stored
in the file. Nothing is evaluated until `UpdateFields` is called, which lists
the fields it computes. Page numbers need a layout, given as
`UpdateOptions.Paginate`; package `layout/pages` provides it.

```go
doc := document.New()
body, err := doc.Body()
if err != nil {
	return err
}
for range 2 {
	p, err := body.AddParagraph("Figure ")
	if err != nil {
		return err
	}
	if _, err := p.AddField("SEQ Figure", "?"); err != nil {
		return err
	}
}
report, err := doc.UpdateFields(document.UpdateOptions{})
if err != nil {
	return err
}
fmt.Println(report.Updated)
```

## Content controls

```go
doc := document.New()
body, err := doc.Body()
if err != nil {
	return err
}
p, err := body.AddParagraph("Status: ")
if err != nil {
	return err
}
if _, err := p.AddContentControl(document.ControlDefinition{
	Type: document.DropDownControl,
	Tag:  "status",
	Items: []document.ListItem{
		{Display: "Open", Value: "o"},
		{Display: "Closed", Value: "c"},
	},
}, "Open"); err != nil {
	return err
}
controls, err := doc.ContentControls()
if err != nil {
	return err
}
for _, c := range controls {
	if err := c.Select(1); err != nil {
		return err
	}
	fmt.Println(c.Tag(), c.Text())
}
```

`BindControls` fills data-bound controls and the custom XML behind them.

## More

Comments, footnotes and endnotes, bookmarks, links, sections, styles, lists,
editing protection and properties are in the package documentation, with
examples. `Append`, `SplitSections` and `SplitHeadings` merge and split
documents.

Removing content removes the notes and comments that only it referred to, and
leaves no half of a field, range or reference behind.
