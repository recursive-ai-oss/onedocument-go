# Changelog

## 1.0.0 (unreleased)

The first release: a pure-Go library for Word, Excel and PowerPoint documents.

- Reads, edits, creates and writes DOCX, XLSX and PPTX with their macro,
  template and Flat OPC forms, keeping what is not changed byte for byte.
- XLSB, RTF, OpenDocument, CSV, HTML and Markdown in both directions; XLS
  read and written; DOC, PPT and the Office 2003 XML formats read.
- Workbooks print with the columns and default rows Excel measures from the
  normal font, at any display scaling (`render.WithDisplayScale`).
- A formula without a stored value shows its calculated result when a workbook
  is rendered or written as HTML, Markdown, CSV or text.
- Formulas and recalculation, pivot tables, fields and tracked changes. A
  formula shared by or filled into many cells is evaluated without being
  copied for each (`calc.Evaluator.EvalShifted`).
- Charts are made, changed and removed in workbooks, documents and
  presentations (`chart.Spec`, `chart.Editor`). Settings can be turned off
  again, and an edit in which a method fails leaves the chart as it was. A
  chart added to a slide without a size gets 5 inches by 3.
- Charts are converted to and from OpenDocument text documents,
  spreadsheets and presentations.
- Templates for all three kinds of document, and mail merge, with address
  blocks, greeting lines, `COMPARE` and database tables from rows you supply.
  A chart in a Word or PowerPoint template is filled through the workbook
  it plots.
- Layout and rendering to PDF (tagged), SVG and pictures, including charts,
  SmartArt, equations, cell patterns and gradients. Render results and loss
  reports name every font that was replaced by another.
- `presentation.ResolveCache` works out what many slides inherit while reading
  each layout and master once.
- Tables that name one of PowerPoint's built-in styles without defining it are
  formatted with definitions of our own, measured from PowerPoint's output.
- `ReplaceText` (which matches case) in all three kinds of document,
  `AddStyledParagraph`, column widths of Word tables,
  and `Value.AsNumber`, `AsText` and `AsBool`.
- Damaged ZIP packages are recovered where possible.
- Encryption, digital signatures, redaction, sanitising and accessibility
  checks.
- The `onedocument` command.
