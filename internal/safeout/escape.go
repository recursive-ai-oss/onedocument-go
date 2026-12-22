// Package safeout writes values taken from untrusted files into markup: link
// targets, HTML text and attribute values, and CSS strings. A value written
// through it cannot end the place it is written to.
package safeout

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// clean replaces what markup cannot hold, NUL and the other control
// characters except tab, line feed and carriage return, by U+FFFD.
func clean(r rune) rune {
	if r == '\t' || r == '\n' || r == '\r' {
		return r
	}
	if r < ' ' || r >= 0x7f && r <= 0x9f || r == 0xFFFE || r == 0xFFFF {
		return utf8.RuneError
	}
	return r
}

var textEscapes = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;")

var attrEscapes = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;", "`", "&#96;",
	"\t", "&#9;", "\n", "&#10;", "\r", "&#13;")

// Text returns s as the text of an HTML element. It is for elements whose
// content HTML reads as text: not for style or script, whose content no
// escaping of this kind applies to.
func Text(s string) string { return textEscapes.Replace(strings.Map(clean, s)) }

// Attr returns s as the value of a quoted HTML attribute.
func Attr(s string) string { return attrEscapes.Replace(strings.Map(clean, s)) }

// CSSString returns s as a double-quoted CSS string (CSS Syntax Module Level
// 3, 4.3.5). Quotes, backslashes, angle brackets, ampersands and control
// characters are written as escapes, so the result holds no "</", "<!--" or
// "-->" and may stand in a style element. In a style attribute it still has to
// go through [Attr].
func CSSString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == 0:
			b.WriteRune(utf8.RuneError)
		case r < ' ' || r >= 0x7f && r <= 0x9f || r == '"' || r == '\'' || r == '\\' || r == '<' || r == '>' || r == '&' ||
			r == 0x2028 || r == 0x2029:
			b.WriteByte('\\')
			b.WriteString(strconv.FormatInt(int64(r), 16))
			b.WriteByte(' ') // ends the escape
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
