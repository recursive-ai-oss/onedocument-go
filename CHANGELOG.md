# Changelog

## 1.0.0 (unreleased)

The first release: a pure-Go library for Word, Excel and PowerPoint documents.

- Reads, edits, creates and writes DOCX, XLSX and PPTX with their macro,
  template and Flat OPC forms, keeping what is not changed byte for byte.
- XLSB, RTF, OpenDocument, CSV, HTML and Markdown in both directions; XLS
  read and written; DOC, PPT and the Office 2003 XML formats read.
- Formulas and recalculation, pivot tables, fields and tracked changes.
- Templates for all three kinds of document, and mail merge.
- Layout and rendering to PDF (tagged), SVG and pictures.
- Tables that name one of PowerPoint's built-in styles without defining it are
  formatted with definitions of our own, measured from PowerPoint's output.
- Encryption, digital signatures, redaction, sanitising and accessibility
  checks.
- The `onedocument` command.
