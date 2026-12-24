# Rendering

Documents, presentations and workbooks can be painted as PDF, SVG, PNG, JPEG,
TIFF and WebP. The layout is this library's own: see [Limits](limits.md).

## In one call

```go
fonts := layout.NewFonts()
if err := fonts.AddDir("fonts"); err != nil {
	return err
}
if _, err := onedocument.Convert("report.docx", "report.pdf", onedocument.WithFonts(fonts)); err != nil {
	return err
}
```

Without `WithFonts`, the fonts installed on the machine are used, and the same
file can look different on another one. `WithPages("1-3")` selects pages;
`WithPDFOptions`, `WithImageOptions` and `WithSVGOptions` set the rest.

## Fonts

Lay out with the fonts the document was written with, or with fonts of the same
metrics, or lines and pages will break elsewhere. A family that is not found is
replaced and listed in `Result.Substitutions`. Fonts embedded in a Word document
are used too, unless `render.WithoutEmbeddedFonts` is given. The fonts of Office
are not part of this library.

## Pages and pictures

Each kind of document has its own painting package, so a program links only what
it uses: `render/pages` (Word), `render/slides`, `render/sheets`. All return a
`render.Result`:

```go
doc, err := document.OpenFile("report.docx")
if err != nil {
	return err
}
defer doc.Close()
fonts := layout.NewFonts()
if err := fonts.AddDir("fonts"); err != nil {
	return err
}
result, err := pages.Paint(doc, render.WithFonts(fonts))
if err != nil {
	return err
}
for i := range result.Pages {
	out, err := os.Create(fmt.Sprintf("page-%d.png", i+1))
	if err != nil {
		return err
	}
	err = result.WritePNG(out, i, 144)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
}
fmt.Println(result.Notes) // what was left out or approximated
```

A painted workbook shows the values the file holds. Call `Recalculate` first if
they may be stale.

Many programs write formulas without their results, which Excel computes when it
opens the file. Such a formula shows its calculated result here too, in pages,
PDF, images and SVG, and in HTML, Markdown, CSV and text. The rules:

- A stored value stands, however old, also where a missing one depends on it. A
  stored empty text is a value.
- The workbook is not changed, and saving it writes the formulas as they were.
  Opening a file still calculates nothing, and the streaming readers give what
  the file holds.
- A formula that gives an error shows the error. One that cannot be computed,
  for one over a limit, is left blank, noted in the result's notes or the loss
  report, and listed by `Workbook.Defects`.
- `Workbook.SetDisplayCalculation` takes the options of a calculation, such as
  `WithClock` for `TODAY` and `NOW`, and `StoredValuesOnly` to leave such cells
  blank. The time of `render.WithTime` is what pages see.

Slides are painted as PowerPoint exports them: text set to shrink on overflow is
shrunk by the scale the file stores, and a shape set to fit its text keeps its
stored height. PowerPoint fits them again only when the text is edited. For
slides whose text has grown since, such as slides filled from a template, give
`render.WithAutofit(layout.AutofitStoredFirst)`, which works out what the file
does not store.

## PDF and tagged PDF

`Result.WritePDF` writes a tagged PDF: its structure, reading order and the
alternative text of pictures. The zero `render.PDFOptions` claims no profile;
set `Profile` to claim one, such as PDF/UA-1. A claim is about the file's
form: whether the content is accessible (alternative text, headings, a title) is
for the document to get right, and package `accessibility` checks it.

```go
deck, err := presentation.OpenFile("deck.pptx")
if err != nil {
	return err
}
defer deck.Close()
fonts := layout.NewFonts()
if err := fonts.AddDir("fonts"); err != nil {
	return err
}
result, err := slides.Paint(deck, render.WithFonts(fonts))
if err != nil {
	return err
}
out, err := os.Create("deck.pdf")
if err != nil {
	return err
}
err = result.WritePDF(out, render.PDFOptions{Title: "Quarterly results", Profile: render.PDFUA1})
if cerr := out.Close(); err == nil {
	err = cerr
}
if err != nil {
	return err
}
```

## Layout without painting

`layout/pages`, `layout/slides` and `layout/sheets` say where every line, table
and shape lands, and lead back to the object it came from.
