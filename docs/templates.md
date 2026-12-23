# Templates

Package `template` fills a Word, Excel or PowerPoint file with data. The file is
an ordinary document with tags typed into it, so whoever designs it needs no
tools but the application.

## Tags

| Tag | Meaning |
|---|---|
| `{{ expression }}` | prints a value |
| `{% for item in expression %} … {% else %} … {% endfor %}` | repeats; the `else` part is used when there is nothing to repeat |
| `{% if a %} … {% elif b %} … {% else %} … {% endif %}` | conditions |
| `{% include 'name' %}` | inserts another template (`WithIncludes`) |
| `{% raw %} … {% endraw %}` | prints delimiters as text |
| `{# … #}` | a comment |
| `{% image e width=2in height= fit=contain alt='…' %}` | a picture from bytes, base64 text or a data URI. A size is in `px` (the default), `pt`, `in`, `cm`, `mm` or `emu`; `fit` is `contain`, `stretch`, or `cover` where the picture can be cropped |
| `{% html e %}`, `{% markdown e %}` | formatted text in a Word document; plain text in a presentation; in a workbook they are left out and reported |

`{%-` and `-%}` remove the white space beside a tag. A tag never spans two
paragraphs.

## Expressions

Expressions are Excel formulas, with Excel's functions: `{{ TEXT(total,
"#,##0.00") }}`, `{{ UPPER(customer.name) }}`, `{% if total > 100 %}`. There are
two additions:

- a dotted path, `customer.name`, reads a member of the data;
- a member of a collection is the array of that member of every item, so
  `SUM(items.price * items.qty)` works.

Inside a loop, `loop.index` (from 1), `loop.index0`, `loop.revindex`,
`loop.first`, `loop.last` and `loop.length` say where it is. In an output tag,
`link(url, text)` makes a hyperlink (`http`, `https`, `mailto`, `tel` or a
`#bookmark`).

## Data

Structs (the `template` tag renames a field, `-` hides it), maps with string
keys, slices and `iter.Seq`, numbers, strings, booleans, `time.Time`, `[]byte`,
`json.RawMessage`, XML (`template.XML`) and database rows. Names match without
regard to case when no name is spelled exactly.

## Rendering

```go
t, err := template.Open("invoice-template.docx")
if err != nil {
	return err
}
report, err := t.RenderFile("invoice.docx", map[string]any{
	"customer": "Ada",
	"items": []map[string]any{
		{"name": "Pen", "qty": 2, "price": 1.5},
		{"name": "Ink", "qty": 1, "price": 4},
	},
})
if err != nil {
	return err
}
for _, d := range report.Defects {
	fmt.Println(d.Code, d.Message) // such as a name the data does not have
}
```

- A mistake in a tag fails when the template is read, with a `*ParseError`
  listing all of them.
- Missing data prints as nothing and is listed in the report. With
  `template.Strict()` it is an error.
- A `Template` can be rendered any number of times, from several goroutines.
- `onedocument.RenderTemplate` also converts the result, for example to PDF.

## One template, several formats

Render once into memory, open the result and save it as often as needed. A
workbook template that is to be converted needs `template.Recalculate()`, which
`RenderTemplate` adds by itself.

```go
t, err := template.Open("invoice-template.docx")
if err != nil {
	return err
}
var filled bytes.Buffer
report, err := t.Render(&filled, map[string]any{"customer": "Ada"})
if err != nil {
	return err
}
for _, d := range report.Defects {
	fmt.Println(d.Code, d.Message)
}
f, err := onedocument.OpenBytes(filled.Bytes())
if err != nil {
	return err
}
defer f.Close()
for _, name := range []string{"invoice.docx", "invoice.pdf"} {
	losses, err := f.SaveFile(name)
	if err != nil {
		return err
	}
	for _, l := range losses.Losses() {
		fmt.Println(name, l.Code, l.Message)
	}
}
```

## Where a block repeats

In a Word document the place of a block's tags decides what repeats: tags in
different paragraphs repeat paragraphs, in different cells of a table row the
row, in different sections the sections. `scope=` overrides it
(`paragraph`, `table-row`, `table`, `section`, `inline`). A paragraph or row that
holds only block tags leaves nothing behind. Every story is filled, headers and
text boxes included.

A chart in a Word document or on a slide is filled through the workbook it plots, the one
"Edit data" opens: tags typed into its cells are filled as in any workbook, and
the series grow with the rows. The chart reads the data as a whole, not the
variables of a loop around it. A chart without tags is left as it is.

In a workbook, tags stand in the text of cells, sheet names, comments, headers,
footers and text boxes. A block across cells repeats rows (`scope=column` or
`scope=sheet` change that), a cell holding one expression gets a typed value,
and formulas are moved with their cells. `template.Recalculate()` calculates the
result; without it the workbook asks to be calculated when opened.

In a presentation, a block repeats paragraphs, table rows, shapes or whole
slides (`scope=slide`). A copy of a slide has a chart of its own, filled like
the first.

## Mail merge

Package `mailmerge` fills a Word document's own merge fields (`MERGEFIELD`, `IF`,
`NEXT` and the others), for documents that already have them:

```go
letter, err := document.OpenFile("letter.docx")
if err != nil {
	return err
}
defer letter.Close()
people := []map[string]any{{"Name": "Ada"}, {"Name": "Alan"}}
result, err := mailmerge.Merge(letter, people)
if err != nil {
	return err
}
for i, file := range result.Documents {
	if err := os.WriteFile(fmt.Sprintf("letter-%d.docx", i+1), file, 0o600); err != nil {
		return err
	}
}
```

`mailmerge.WithMode(mailmerge.SingleDocument)` makes one document of all the
records. Numbers and dates are formatted in US English. The data source that the
document names is never opened.

`ADDRESSBLOCK` and `GREETINGLINE` find names and addresses by the document's
column mapping or by usual member names, and `mailmerge.WithFieldMap` says it
outright. `DATABASE` fields become tables when `mailmerge.WithDatabase` supplies
the rows.

## Untrusted templates and data

Both may be untrusted. `template.Limits` bounds rows, loop iterations, nesting
and output; `mailmerge.MaxRecords` and `mailmerge.MaxOutputBytes` do for mail
merge. Nothing is read from disk or the network except through `WithIncludes`
and functions you add.
