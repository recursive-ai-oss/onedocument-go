package template

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokenKind uint8

const (
	tokText tokenKind = iota
	tokObject
	tokOutput
	tokTag // {% … %}
	tokComment
	tokBad // already reported
)

// token is a piece of a unit's text.
type token struct {
	kind tokenKind
	seg  int
	off  int    // in characters of the unit's text
	text string // text, or the inside of a tag
	src  int    // characters between the tag's start and its inside

	// Set by parsing.
	name    string // of a tag
	expr    *expr
	opts    map[string]string
	block   *block
	include string
}

// lexer splits the units of one story, in order: a raw block may span units.
type lexer struct {
	d     Delimiters
	raw   bool // inside {% raw %}
	rawAt int  // the unit and offset that opened it
	rawNd *node
}

// chars is the text of a unit with where its segments are.
type chars struct {
	s           string
	starts, ids []int // byte offset and index of each segment with text
	objs, at    []int // index and byte offset of each object
}

// seg returns the segment holding byte i.
func (c *chars) seg(i int) int {
	j, found := slices.BinarySearch(c.starts, i)
	if !found {
		j--
	}
	if j < 0 {
		return 0
	}
	return c.ids[j]
}

// end returns where the segment holding byte i ends.
func (c *chars) end(i int) int {
	j, found := slices.BinarySearch(c.starts, i)
	if found {
		j++
	}
	if j < len(c.starts) {
		return c.starts[j]
	}
	return len(c.s)
}

func unitText(n *node) chars {
	var c chars
	var b strings.Builder
	for i, s := range n.segments {
		switch {
		case s.object:
			c.objs, c.at = append(c.objs, i), append(c.at, b.Len())
		case s.text != "":
			c.starts, c.ids = append(c.starts, b.Len()), append(c.ids, i)
			b.WriteString(s.text)
		}
	}
	c.s = b.String()
	return c
}

// find returns the position of the first opener at or after i, and its kind.
func (l *lexer) find(s string, i int) (int, tokenKind, string) {
	a, b, c := l.d.ExpressionOpen, l.d.BlockOpen, l.d.CommentOpen
	for ; i < len(s); i++ {
		switch rest := s[i:]; {
		case rest[0] == a[0] && strings.HasPrefix(rest, a):
			return i, tokOutput, a
		case rest[0] == b[0] && strings.HasPrefix(rest, b):
			return i, tokTag, b
		case rest[0] == c[0] && strings.HasPrefix(rest, c):
			return i, tokComment, c
		}
	}
	return -1, tokText, ""
}

func isQuote(r rune) (rune, bool) {
	switch r {
	case '"', '“', '”', '„', '‟':
		return '"', true
	case '\'', '‘', '’', '‚', '‛':
		return '\'', true
	}
	return 0, false
}

// closeAt returns where close stands at or after i, outside string literals.
func closeAt(s string, i int, close string) int {
	var in rune
	for j := i; j < len(s); {
		if in == 0 && strings.HasPrefix(s[j:], close) {
			return j
		}
		r, n := utf8.DecodeRuneInString(s[j:])
		if q, ok := isQuote(r); ok {
			switch in {
			case 0:
				in = q
			case q:
				in = 0
			}
		}
		j += n
	}
	return -1
}

// lexed is a token with its byte range in the unit's text.
type lexed struct {
	token
	from, to int
}

// endRaw finds {% endraw %} at or after i and returns its byte range.
func (l *lexer) endRaw(s string, i int) (from, to int, ok bool) {
	for {
		j := strings.Index(s[i:], l.d.BlockOpen)
		if j < 0 {
			return 0, 0, false
		}
		j += i
		k := strings.Index(s[j+len(l.d.BlockOpen):], l.d.BlockClose)
		if k < 0 {
			return 0, 0, false
		}
		k += j + len(l.d.BlockOpen)
		inner := strings.TrimSuffix(strings.TrimPrefix(s[j+len(l.d.BlockOpen):k], "-"), "-")
		if strings.TrimSpace(inner) == "endraw" {
			return j, k + len(l.d.BlockClose), true
		}
		i = j + 1
	}
}

// lex splits a unit into tokens. report is called for a tag left open.
func (l *lexer) lex(n *node, report func(code string, off int, msg string)) []token {
	c := unitText(n)
	s := c.s
	var list []lexed
	offAt, offBytes := 0, 0
	runes := func(i int) int { // characters before byte i; i never decreases
		offAt += utf8.RuneCountInString(s[offBytes:i])
		offBytes = i
		return offAt
	}
	addText := func(from, to int) {
		// A token for each segment the text crosses.
		for from < to {
			seg, end := c.seg(from), min(to, c.end(from))
			list = append(list, lexed{token{kind: tokText, seg: seg, off: runes(from), text: s[from:end]}, from, end})
			from = end
		}
	}
	pos := 0
	for {
		if l.raw {
			from, to, ok := l.endRaw(s, pos)
			if !ok {
				addText(pos, len(s))
				break
			}
			addText(pos, from)
			list = append(list, lexed{token{kind: tokComment, seg: c.seg(from), off: runes(from)}, from, to})
			l.raw, pos = false, to
			continue
		}
		at, kind, open := l.find(s, pos)
		if at < 0 {
			addText(pos, len(s))
			break
		}
		addText(pos, at)
		inner := at + len(open)
		closer := l.d.ExpressionClose
		var end int
		switch kind {
		case tokTag:
			closer = l.d.BlockClose
			end = closeAt(s, inner, closer)
		case tokComment:
			closer = l.d.CommentClose
			if j := strings.Index(s[inner:], closer); j >= 0 {
				end = inner + j
			} else {
				end = -1
			}
		default:
			end = closeAt(s, inner, closer)
		}
		seg, off := c.seg(at), runes(at)
		if end < 0 {
			report(codeUnclosedTag, off, "the tag is not closed in its paragraph")
			list = append(list, lexed{token{kind: tokText, seg: seg, off: off, text: s[at:]}, at, len(s)})
			break
		}
		next := end + len(closer)
		body := s[inner:end]
		trimPrev := strings.HasPrefix(body, "-")
		if trimPrev {
			body = body[1:]
			inner++
		}
		trimAfter := strings.HasSuffix(body, "-")
		if trimAfter {
			body = body[:len(body)-1]
		}
		if trimPrev {
			// White space before the tag goes, back to other content.
			for k := len(list) - 1; k >= 0 && list[k].kind == tokText; k-- {
				list[k].text = strings.TrimRightFunc(list[k].text, unicode.IsSpace)
				if list[k].text != "" {
					break
				}
			}
		}
		trimmed := strings.TrimLeftFunc(body, unicode.IsSpace)
		inner += len(body) - len(trimmed)
		body = strings.TrimRightFunc(trimmed, unicode.IsSpace)
		t := token{kind: kind, seg: seg, off: off, text: body}
		t.src = utf8.RuneCountInString(s[at:inner])
		if kind == tokTag && body == "raw" {
			t = token{kind: tokComment, seg: seg, off: off}
			l.raw, l.rawAt, l.rawNd = true, off, n
		}
		list = append(list, lexed{t, at, next})
		pos = next
		if trimAfter {
			pos = len(s) - len(strings.TrimLeftFunc(s[next:], unicode.IsSpace))
		}
	}
	// Objects go where they stand: one inside a tag follows the tag.
	tokens := make([]token, 0, len(list)+len(c.objs))
	o := 0
	for _, t := range list {
		for o < len(c.objs) && c.at[o] <= t.from {
			tokens = append(tokens, token{kind: tokObject, seg: c.objs[o]})
			o++
		}
		if t.kind != tokText || t.text != "" {
			tokens = append(tokens, t.token)
		}
	}
	for ; o < len(c.objs); o++ {
		tokens = append(tokens, token{kind: tokObject, seg: c.objs[o]})
	}
	return tokens
}
