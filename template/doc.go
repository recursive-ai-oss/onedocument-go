// Package template fills document templates with data.
//
// Filling a template file. Missing data prints as nothing and is listed in the
// Report; Strict makes it an error.
//
//	t, err := template.Open("invoice-template.docx")
//	if err != nil {
//		return err
//	}
//	if _, err := t.RenderFile("invoice.docx", map[string]any{"customer": "Ada"}); err != nil {
//		return err
//	}
//
// The language is Liquid and Jinja style blocks around Excel formulas:
//
//	{{ expression }}                                  prints a value
//	{% for item in expression %} … {% else %} … {% endfor %}
//	{% if a %} … {% elif b %} … {% else %} … {% endif %}
//	{% include 'name' %}                              inserts another template
//	{% raw %} … {% endraw %}                          prints delimiters as text
//	{# … #}                                           a comment
//	{% image e width= height= fit= alt= %}, {% html e %}, {% markdown e %}
//
// A "-" just inside a delimiter, as in {%- or -}}, removes the white space
// beside the tag. A tag never spans two paragraphs.
//
// Expressions are Excel formulas, evaluated by package calc with its function
// library and the functions given to [WithFunctions]. Two things are added to
// Excel's syntax: a dotted path such as customer.name reads a member of the
// data, and a member of a collection is the array of that member of every item,
// so SUM(items.price * items.qty) works. In an output tag, link(url, text)
// makes a hyperlink when the scheme of url is http, https, mailto or tel, or
// url is #bookmark.
//
// A template is parsed once, by [New], [Open] or [ParseText], and can then be
// rendered any number of times, from several goroutines at once. The same
// template and data give the same bytes, except when an expression reads the
// time and no [WithClock] is set. Both the template and the data may be
// untrusted: see [Limits]. Nothing is read from disk or the network other than
// through [WithIncludes] and the caller's functions.
//
// In a word-processing document every story is filled: the body, headers,
// footers, footnotes, endnotes, comments and text boxes. A tag may be split
// over several runs, and what it prints is formatted as the run it begins in.
// A block whose tags stand in different paragraphs repeats or drops those
// paragraphs; in different cells of a table row, the row; in different
// sections, the sections. The option scope=paragraph, table-row, table,
// section or inline overrides this. A paragraph or a table row that holds only
// block tags leaves nothing behind.
//
// In a workbook the text of cells, sheet names, comments, headers, footers and
// text boxes is filled, and formulas are moved rather than filled. In a
// presentation the slides and their notes are filled, and a block can repeat
// whole slides. See [New].
package template
