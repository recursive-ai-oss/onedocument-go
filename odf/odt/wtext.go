package odt

import (
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/odf/internal/odftext"
)

// escape makes a string safe in XML, leaving out the characters XML cannot
// hold.
func escape(s string) string { return odftext.Escape(s) }

type tokens = odftext.Tokens

// field is a field whose result is being read.
type field struct {
	instr   strings.Builder
	result  bool
	element string // the text element it becomes, "" for none
	attrs   string
	text    strings.Builder
	span    string
	link    bool
	emitted bool
}

var writtenFields = map[string]string{
	"PAGE": "page-number", "NUMPAGES": "page-count", "DATE": "date", "TIME": "time", "TITLE": "title",
	"SUBJECT": "subject", "AUTHOR": "author-name", "KEYWORDS": "keywords", "COMMENTS": "description",
	"FILENAME": "file-name", "REF": "bookmark-ref", "PAGEREF": "bookmark-ref", "SEQ": "sequence",
}

// begin decides what a field becomes once its instruction is known.
func (x *exporter) beginField(f *field, t *tokens) {
	if f.result {
		return
	}
	f.result = true
	code := document.ParseFieldCode(f.instr.String())
	name := strings.ToUpper(code.Type)
	arg := ""
	if len(code.Arguments) > 0 {
		arg = code.Arguments[0]
	}
	if name == "HYPERLINK" {
		href := arg
		if anchor, ok := code.Switch("l"); ok {
			href = arg + "#" + anchor
		}
		if href != "" {
			f.link = true
			t.Markup(`<text:a xlink:type="simple" xlink:href="` + escape(href) + `">`)
		}
		return
	}
	element := writtenFields[name]
	switch {
	case element == "":
	case element == "bookmark-ref" && arg != "":
		f.element = element
		format := "text"
		if name == "PAGEREF" {
			format = "page"
		}
		f.attrs = ` text:ref-name="` + escape(arg) + `" text:reference-format="` + format + `"`
	case element == "sequence" && arg != "":
		f.element = element
		f.attrs = ` text:name="` + escape(arg) + `"`
		x.sequences[arg] = true
	case element == "page-number":
		f.element, f.attrs = element, ` text:select-page="current"`
	case element != "bookmark-ref" && element != "sequence":
		f.element = element
	}
	if f.element == "" {
		x.approximate("fields", "a field with no counterpart keeps its last result as text")
	}
}

func (x *exporter) endField(f *field, t *tokens) {
	switch {
	case f.link:
		t.Markup("</text:a>")
		f.link = false
	case f.element != "" && !f.emitted:
		f.emitted = true
		t.Spanned(f.span, "<text:"+f.element+f.attrs+">"+escape(f.text.String())+"</text:"+f.element+">")
	}
}
