# onedocument

Under development. Nothing is published yet, and the API can still change.

**Read, edit, calculate, fill and render Word, Excel and PowerPoint files in
pure Go.** One module takes a document from its bytes to a PDF: no Office, no
LibreOffice, no cgo.

![An invoice with a table, totals, a bar chart and a numbered list, rendered to a page](docs/img/report.png)

This page is a Word template filled from an Excel file and written as a PDF.
This is nearly the [whole program](examples/report/main.go):

```go
lines, err := spreadsheet.ReadFile[line]("order.xlsx") // line is a struct: Item, Quantity, Price
if err != nil {
	return err
}
data := map[string]any{
	"number":   "Q-2026-0147",
	"date":     time.Date(2026, 3, 2, 0, 0, 0, 0, time.UTC),
	"customer": "Marrowby Primary School",
	"address":  "4 Orchard Row, Marrowby MB3 7XY",
	"lines":    lines,
}
_, err = onedocument.RenderTemplate("invoice.docx", data, "report.pdf") // or report.docx
```

## Why onedocument

- **Your files survive an edit.** Parts you don't touch are written back byte
  for byte, and markup the library doesn't know stays where it was.
- **It calculates.** Excel's functions, dynamic arrays, `LET` and `LAMBDA`,
  and pivot tables, with recalculation of only what changed.
- **It renders.** Word pages, sheets and slides, with charts, SmartArt and
  equations, to tagged PDF, images and SVG.
- **Templates in all three kinds.** Write the template in Word, Excel or
  PowerPoint; loops and conditions in the text, Excel formulas as expressions.
- **More than the three formats.** Also XLS, XLSB, RTF, OpenDocument, CSV, HTML
  and Markdown, and it reads old DOC and PPT files
  ([what is read and written](docs/formats.md)).
- **Built for files you don't trust.** No `unsafe`, no network access, macros
  are never run, and every read has [limits](docs/security.md).

## Install

```sh
go get recursiveai.org/go/onedocument
```

## Quick start

Convert a file as it is, without a template:

```go
_, err := onedocument.Convert("invoice.docx", "invoice.pdf")
```

Edit a workbook and recalculate it:

```go
wb, err := spreadsheet.OpenFile("sales.xlsx")
if err != nil {
	return err
}
defer wb.Close()
sales := wb.Sheet("Sales") // if there is no such sheet, SetNumber says so
if err := sales.Cell("B2").SetNumber(1200); err != nil {
	return err
}
if _, err := wb.Recalculate(); err != nil {
	return err
}
return wb.SaveFile("sales.xlsx")
```

Replace text in a Word file:

```go
doc, err := document.OpenFile("contract.docx")
if err != nil {
	return err
}
defer doc.Close()
if _, err := doc.ReplaceText("Acme Ltd", "Example Ltd"); err != nil {
	return err
}
return doc.SaveFile("contract.docx")
```

## Documentation

[Word](docs/documents.md) · [Excel](docs/spreadsheets.md) ·
[PowerPoint](docs/presentations.md) · [Charts](docs/charts.md) ·
[Templates](docs/templates.md) ·
[Rendering](docs/rendering.md) · [Formats](docs/formats.md) ·
[Command line](docs/command.md) · [What it doesn't do](docs/limits.md)

Not affiliated with Microsoft. Licensed under either of the Apache License 2.0
or the MIT licence, at your option.
