package odt

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/markup"
)

// escape makes a string safe in XML, leaving out the characters XML cannot
// hold.
func escape(s string) string {
	if !xmltok.ValidString(s) {
		s = strings.Map(func(r rune) rune {
			if r == utf8.RuneError || !xmltok.ValidString(string(r)) {
				return -1
			}
			return r
		}, s)
	}
	return markup.Escape(s)
}

// token is a piece of the content of a paragraph. White space can only be
// encoded once the whole paragraph is known.
type token struct {
	text string // character data, or
	xml  string // markup, or
	span string // the style of the run the two belong to
}

type tokens []token

func (t *tokens) markup(xml string)        { *t = append(*t, token{xml: xml}) }
func (t *tokens) spanned(span, xml string) { *t = append(*t, token{xml: xml, span: span}) }
func (t *tokens) chars(span, text string)  { *t = append(*t, token{text: text, span: span}) }

func isWhite(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// encode writes the content of a paragraph. A space is written as itself only
// where no reader would drop it: between two other characters (Part 3, 6.1.2).
func (t tokens) encode() string {
	var b strings.Builder
	span := ""
	enter := func(s string) {
		if s == span {
			return
		}
		if span != "" {
			b.WriteString("</text:span>")
		}
		if span = s; s != "" {
			b.WriteString(`<text:span text:style-name="` + escape(s) + `">`)
		}
	}
	solid := false // the last thing written is a character other than white space
	for i, k := range t {
		if k.text == "" {
			enter(k.span)
			b.WriteString(k.xml)
			// Elements that only mark a place do not separate characters,
			// but it is safe to treat them as if they did.
			solid = false
			continue
		}
		enter(k.span)
		s := k.text
		for len(s) > 0 {
			switch s[0] {
			case '\t':
				b.WriteString("<text:tab/>")
				solid, s = false, s[1:]
			case '\n':
				b.WriteString("<text:line-break/>")
				solid, s = false, s[1:]
			case '\r':
				s = s[1:]
			case ' ':
				n := 1
				for n < len(s) && s[n] == ' ' {
					n++
				}
				s = s[n:]
				followed := len(s) > 0 && !isWhite(s[0])
				if len(s) == 0 && i+1 < len(t) && t[i+1].text != "" {
					followed = !isWhite(t[i+1].text[0])
				}
				if solid && followed {
					b.WriteByte(' ')
					n--
					solid = false
				}
				if n == 1 {
					b.WriteString("<text:s/>")
				} else if n > 1 {
					b.WriteString(`<text:s text:c="` + strconv.Itoa(n) + `"/>`)
				}
				solid = false
			default:
				j := 1
				for j < len(s) && !isWhite(s[j]) {
					j++
				}
				b.WriteString(escape(s[:j]))
				solid, s = true, s[j:]
			}
		}
	}
	enter("")
	return b.String()
}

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
			t.markup(`<text:a xlink:type="simple" xlink:href="` + escape(href) + `">`)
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
		t.markup("</text:a>")
		f.link = false
	case f.element != "" && !f.emitted:
		f.emitted = true
		t.spanned(f.span, "<text:"+f.element+f.attrs+">"+escape(f.text.String())+"</text:"+f.element+">")
	}
}
