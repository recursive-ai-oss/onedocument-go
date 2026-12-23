# onedocument documentation

The API reference is in the package documentation. These pages answer what it
does not.

| Page | What is in it |
|---|---|
| [Formats](formats.md) | what is read and written, and what a conversion loses |
| [Spreadsheets](spreadsheets.md) | cells, streaming, struct binding, calculation, pivot tables |
| [Documents](documents.md) | paragraphs, tables, revisions, fields, content controls |
| [Presentations](presentations.md) | slides, placeholders, text and notes |
| [Charts](charts.md) | making and changing charts |
| [Templates](templates.md) | the template language and mail merge |
| [Rendering](rendering.md) | PDF, tagged PDF, pictures and fonts |
| [Security](security.md) | untrusted files, encryption, signatures, redaction, sanitising |
| [Limits](limits.md) | what is not supported or differs from Office |
| [Command](command.md) | the `onedocument` command line tool |

## Which package

The import path of the module is `recursiveai.org/go/onedocument`.

| You have | Import |
|---|---|
| a file of any kind, and one job to do: convert, extract text, fill a template | the root package, `onedocument` |
| Excel workbooks | `spreadsheet` (with `xlsb`, `biff`, `csv`, `odf/ods` for the other formats) |
| Word documents | `document` (with `docbin`, `rtf/rtfdoc`, `odf/odt`, `html/htmldoc`, `markdown/mddoc`) |
| PowerPoint presentations | `presentation` (with `pptbin`, `odf/odp`) |

The root package links every format and the painting of pages. A program that
needs one kind of file only is smaller if it imports that package.

## Reports

An error means the job was not done. A report comes with a job that was, and
says where the result differs from what was asked. Read it whenever the result
goes to someone else, and always while a template or a conversion is new.

```go
losses, err := onedocument.Convert("report.docx", "report.pdf")
if err != nil {
	return err // nothing was written
}
for _, l := range losses.Losses() {
	fmt.Println(l.Kind, l.Code, l.Count, l.Message)
}

filled, err := onedocument.RenderTemplate("invoice-template.docx",
	map[string]any{"customer": "Ada"}, "invoice.pdf")
if err != nil {
	return err
}
for _, d := range filled.Defects {
	fmt.Println(d.Severity, d.Code, d.Message)
}
```

| From | What it lists |
|---|---|
| `Convert`, `Save`, `SaveFile` | what the format written could not hold, one entry a kind with its count and first places: content dropped or approximated, and for PDF and pictures the fonts that were not found and what stood in (`pdf.font-substituted`) |
| `RenderTemplate`, `Template.Render` | what was missing or wrong in the data (`template.missing-data`, `template.expression-error`, `template.not-a-collection`), what was left out, and, for `RenderTemplate`, what the conversion lost |

`template.Strict()` turns problems with the data into errors. To fail on any
loss, test `losses.Lossless()` or `len(filled.Defects) == 0`. Codes are stable;
messages are for people.
