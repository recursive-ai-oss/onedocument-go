// Package odftext writes the text of OpenDocument paragraphs.
package odftext

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/markup"
)

// Escape returns s for use in character data or an attribute value, without
// the characters XML cannot hold.
func Escape(s string) string {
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

// Token is a piece of the content of a paragraph. White space can only be
// encoded once the whole paragraph is known.
type Token struct {
	Text string // character data, or
	XML  string // markup, or
	Span string // the style of the run the two belong to
}

// Tokens is the content of one paragraph.
type Tokens []Token

// Markup adds markup.
func (t *Tokens) Markup(xml string) { *t = append(*t, Token{XML: xml}) }

// Spanned adds markup inside the span of a style.
func (t *Tokens) Spanned(span, xml string) { *t = append(*t, Token{XML: xml, Span: span}) }

// Chars adds text in the span of a style; "" is no span.
func (t *Tokens) Chars(span, text string) { *t = append(*t, Token{Text: text, Span: span}) }

func isWhite(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// Encode writes the content of a paragraph. A space is written as itself only
// where no reader would drop it: between two other characters (Part 3, 6.1.2).
func (t Tokens) Encode() string {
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
			b.WriteString(`<text:span text:style-name="` + Escape(s) + `">`)
		}
	}
	solid := false // the last thing written is a character other than white space
	for i, k := range t {
		if k.Text == "" {
			enter(k.Span)
			b.WriteString(k.XML)
			// Elements that only mark a place do not separate characters,
			// but it is safe to treat them as if they did.
			solid = false
			continue
		}
		enter(k.Span)
		s := k.Text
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
				if len(s) == 0 && i+1 < len(t) && t[i+1].Text != "" {
					followed = !isWhite(t[i+1].Text[0])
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
				b.WriteString(Escape(s[:j]))
				solid, s = true, s[j:]
			}
		}
	}
	enter("")
	return b.String()
}
