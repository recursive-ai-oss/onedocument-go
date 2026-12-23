# Benchmarks

A module of its own, so that no library measured against is a requirement of
this one. Each row is one job, done by this library and by others on the same
generated input, through the public API of each. Every contender's output is
checked before it is timed, and `go test` runs the checks alone.

```
go test                      # the checks, without timing
FLOOR_CHECK=1 dotnet ...      # the same for the .NET side: floor <inputs> <row>...
go test -bench XLSXRead -benchmem
./run.sh 5                   # every row, five rounds, into out/results.txt
benchstat -col /lib out/results.txt
```

| Row | Job | Measured against |
|---|---|---|
| XLSXStreamRead | read every value of 100,000 rows of 10 cells | excelize, xlsxreader |
| XLSXStreamWrite | write the same | excelize |
| XLSXEdit | open 20,000 rows, change a cell, save | excelize, tealeg/xlsx |
| XLSRead | read every value of a 20,000-row .xls | extrame/xls |
| RecalcCold | calculate 25,000 formulas of an open workbook | excelize, .NET |
| RecalcIncremental | change one input and bring the results up to date | excelize, .NET |
| DOCXEdit | open 2,000 paragraphs, add one, save | gomutex/godocx |
| DOCXTemplate | fill 600 placeholders | lukasjarosch/go-docx |
| MarkdownImport | Markdown to a document (goldmark only parses) | goldmark |
| PPTXEdit, XLSBRead, XLSBEdit | open, change, save; read values | .NET |
| ODSRead, ODTRead, RTFRead, DOCRead, PPTRead | convert to the Office Open XML format | .NET |
| TextDOCX, TextXLSX, TextPPTX | extract the text | .NET |
| PDFDOCX, PDFXLSX, PDFPPTX | convert to PDF | .NET |

The versions of the Go libraries are in `go.mod`; only libraries under a
permissive licence are required. ".NET" is the program in
`floor/`, which runs the published RecursiveAI.OneDocument 1.0.3 packages.
excelize does not record which formulas depend on a cell, so in
RecalcIncremental it is told which to calculate.
