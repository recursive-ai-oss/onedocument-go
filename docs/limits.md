# Limits

What this library does not do, or does differently from Office.

## Formats

- DOC and PPT are read, not written. So are Word 2003 XML, Excel 2003 XML and
  the XLS files of Excel 2 to 95.
- Of Word 6 and 95 files only the text and some structure is read.
- A conversion between formats is not lossless: see [Formats](formats.md).
- Extended charts are read and painted, but not made or edited: see
  [Charts](charts.md).
- Charts in OpenDocument files are converted in both directions. Waterfall,
  treemap, sunburst, funnel, histogram, Pareto, box and whisker and map charts
  have no OpenDocument counterpart and are left out. What else has none is
  drawn more simply and named in the loss report: pie of pie, drop lines, data
  tables, date axes, display units, the scale of bubbles, gradient fills and
  the like. A chart written to OpenDocument has no replacement picture, so a
  program that cannot draw charts shows an empty frame. LibreOffice has no
  surface charts and shows them as columns.

## Calculation

- Formulas are in the en-US form, with English function names.
- Functions that need a service (`WEBSERVICE`, `RTD`, `STOCKHISTORY`,
  `TRANSLATE`, `IMAGE`, `PY`, the `CUBE` functions and others) fetch nothing.
  `spreadsheet.WithServices` can answer them. Otherwise recalculating keeps the
  value a cell already holds and lists the cell in `Recalculation.Kept`; a cell
  without a value gets an error value.
- Data connections, Power Query, DAX and Solver are not executed. Their parts
  are kept.
- External references use the values stored in the file unless
  `spreadsheet.WithExternalWorkbooks` supplies the workbooks.

## Fields and mail merge

- `UpdateFields` computes the fields its documentation lists, with switches in
  US English. Others keep their stored results.
- Mail merge formats numbers and dates in US English. `MERGEBARCODE` and
  `DISPLAYBARCODE` draw no barcode and are reported. `DATABASE` runs no query:
  it stays as written unless `mailmerge.WithDatabase` supplies the rows, and the
  table formats numbered by `\l` are not reproduced.
- `ADDRESSBLOCK` orders an address by country (`\d`) for the countries whose
  orders are listed in `mailmerge`; others keep the order of the field's format,
  and a part that a country's order has no place for is left out.
  `\l` translates nothing.

## Layout and rendering

The layout is this library's own, not that of Office.

- Line and page breaks can differ from Office's, more so without the fonts the
  document was written with.
- Some features are approximated or left out; `Result.Notes` and
  `Result.Conditions` say which.
- ECMA-376 names the patterns of cell fills without picturing them: they are
  drawn as tiles of this library's own, which may differ from Excel's.
- SmartArt without a stored drawing is laid out here: simple layouts come close
  to Office, elaborate ones differ, and manual moves and resizes are not applied.
- The units of an automatically scaled chart axis can differ from Excel's.
- PowerPoint's built-in table styles have no published definition. A table that
  names one the file does not define is painted with our own, measured from
  PowerPoint's output: the colours, borders and bold text of all 74 styles under
  the Office theme's colour slots. They do not follow the fill, line or effect
  styles of a theme.
- Linked pictures are not fetched and are left out. Animations and transitions
  are not painted.

## Security features

- Certificate-only, rights-managed and third-party encryption cannot be opened.
- Binary, encrypted and single-file (Flat OPC) documents cannot be signed.
  Binary Word signatures of the older CryptoAPI kind are verified only.
- Redaction and sanitising do not read text inside pictures.
