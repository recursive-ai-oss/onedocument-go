# Formats

The format of a file is told from its content, not from its name. Delimited text
that the content cannot show, and Markdown, are the two exceptions: see
`onedocument.Open`.

## What is read and written

| Format | Read | Write | Package |
|---|---|---|---|
| DOCX, DOCM, DOTX, DOTM, also as Flat OPC (`.xml`) | yes | yes | `document` |
| DOC (Word 97 to 2007); the text of Word 6 and 95 | yes | no | `docbin` |
| Word 2003 XML | yes | no | `xml2003/wordml` |
| RTF | yes | yes | `rtf/rtfdoc` |
| ODT, OTT, FODT | yes | yes | `odf/odt` |
| HTML | as a document | from all three kinds | `html/htmldoc`, `htmlsheet`, `htmlslides` |
| Markdown | as a document | from all three kinds | `markdown/mddoc`, `mdsheet`, `mdslides` |
| XLSX, XLSM, XLTX, XLTM, XLAM, also as Flat OPC | yes | yes | `spreadsheet` |
| XLSB | yes | yes | `xlsb` |
| XLS, Excel 97 to 2003 (BIFF8) | yes | yes | `biff` |
| XLS, Excel 2 to 95 | yes | no | `biff` |
| Excel 2003 XML | yes | no | `xml2003/sheetml` |
| ODS, OTS, FODS | yes | yes | `odf/ods` |
| CSV, TSV | yes | yes, one worksheet | `csv` |
| PPTX, PPTM, POTX, POTM, PPSX, PPSM, PPAM, also as Flat OPC | yes | yes | `presentation` |
| PPT (PowerPoint 97 to 2003) | yes | no | `pptbin` |
| ODP, OTP, FODP | yes | yes | `odf/odp` |
| PDF, SVG, PNG, JPEG, TIFF, WebP, plain text | no | from all three kinds | root, `render` |

`onedocument.CanOpen` and `onedocument.CanSave` answer the same for a
`format.Format`.

A file is converted within its kind (a workbook to a workbook format), or to one
of the outputs that every kind has. Asking for a format of another kind is an
error matching `diag.ErrUnsupported`.

## Converting

`Convert` does it in one call. The report lists what the target could not hold,
or what the source held that was not read. It is nil when nothing was lost, and
its methods work on nil.

```go
report, err := onedocument.Convert("report.docx", "report.odt")
if err != nil {
	return err
}
for _, loss := range report.Losses() {
	fmt.Println(loss.Code, loss.Kind, loss.Message)
}
```

Each format package does the same for its own format, without linking the others:

```go
wb, err := spreadsheet.OpenFile("book.xlsx")
if err != nil {
	return err
}
defer wb.Close()
var binary bytes.Buffer
report, err := xlsb.Write(&binary, wb)
if err != nil {
	return err
}
fmt.Println(report.Lossless())
```

Test `Loss.Code`, which is stable, not `Loss.Message`.

## What a conversion loses

A file saved in the Office Open XML format it was opened in loses nothing: parts
that were not changed are copied byte for byte, and changed parts keep the
markup this library does not know. Every other row below is a conversion. The
lists name the main losses; the report of a conversion names those of that file.

| From or to | What does not carry over |
|---|---|
| reading DOC | some drawings and form fields; property values with no counterpart. Word 6 and 95: formatting and pictures; notes, headers and text boxes are appended to the body |
| reading PPT | animations, transitions and other parts with no counterpart, listed by code |
| reading XLS | charts, pivot tables (their cells stay), shapes, text boxes and controls, DDE and OLE links; all drawings of files before Excel 97 |
| writing XLS | rows past 65,536 and columns past IV; charts, shapes, pivot tables (their cells stay), the VBA project of an OOXML workbook, sparklines and newer conditional formats; colours beyond a palette of 56. Tables are written, with structured references as the cells they name. A formula the format cannot hold, such as `LET`, keeps its value only |
| reading XLSB | pivot tables and what else the report names |
| writing XLSB | pivot caches and what the format cannot hold, listed in the report |
| reading Word 2003 XML and Excel 2003 XML | what the package documentation lists by code |
| writing RTF | shapes, charts and diagrams; content controls (their content stays); table styles (written as the formatting they give); floating pictures are written in the line |
| reading ODT | index marks, form controls, ruby text, geometry of some shapes; indexes are kept as text |
| writing ODT | content controls (their content stays), equations (written as text), shapes other than pictures and text boxes |
| reading or writing ODS | embedded objects other than charts, and pivot tables (their cells stay); chart types and settings with no counterpart; what either format cannot express in formulas, conditional formats and page setup |
| reading or writing ODP | embedded objects other than charts, media and animations; chart types and settings with no counterpart; some transitions, fills, effects and shape geometry |
| writing HTML | a document loses comments, headers, footers and shapes, and tracked changes are written as accepted; a workbook loses formulas (their results are shown), comments and drawings; a presentation loses layouts and positions |
| writing Markdown | formatting other than bold, italic, strikethrough and code; merged cells, comments, headers, footers, equations and shapes |
| reading CSV and TSV | nothing but what does not fit the grid; fields are typed as Excel types them |
| writing CSV and TSV | everything but the values of one worksheet, the first visible one; as in Excel, every row is written to the width of the used range |
| plain text | all formatting |

Hidden text, sheets and slides are left out of HTML and Markdown unless asked
for. A conversion that writes ODF or RTF from a model writes a new file: to
change an OpenDocument file without loss, edit its XML through package `odf`.

## Macros

A macro-enabled file is not written in a format that drops its macros: that is
refused. The one exception is a binary XLS, DOC or PPT file, whose VBA project
goes with it into a macro-enabled format and is otherwise left out and reported.
PDF files, pictures and text are new outputs, not copies, and are made from any
of these. Macros are never run.
