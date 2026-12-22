package richtext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Markdown reads a subset of CommonMark 0.31: ATX headings, paragraphs,
// emphasis and strong emphasis, code spans and fenced code blocks, links,
// bullet and ordered lists and block quotes. Raw HTML, images and thematic
// breaks are left out.
func Markdown(s string, o Options) Result {
	b := &builder{o: o}
	if o.MaxBytes > 0 && len(s) > o.MaxBytes {
		b.drop("a fragment over the size limit")
		return b.res
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	m := &mdReader{builder: b}
	m.blocks(strings.Split(s, "\n"), false, 0)
	return b.res
}

type mdReader struct {
	*builder
	lists []mdList
	count int
}

type mdList struct {
	indent  int
	ordered bool
}

// listItem splits "- text" or "1. text".
func listItem(line string) (indent int, ordered bool, text string, ok bool) {
	t := strings.TrimLeft(line, " ")
	indent = len(line) - len(t)
	i := 0
	for i < len(t) && i < 9 && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	switch {
	case i > 0 && i < len(t) && (t[i] == '.' || t[i] == ')'):
		ordered, i = true, i+1
	case i == 0 && len(t) > 0 && strings.IndexByte("-*+", t[0]) >= 0:
		i = 1
	default:
		return 0, false, "", false
	}
	if i < len(t) && t[i] != ' ' && t[i] != '\t' {
		return 0, false, "", false
	}
	return indent, ordered, strings.TrimSpace(t[i:]), true
}

func thematicBreak(t string) bool {
	t = strings.ReplaceAll(t, " ", "")
	return len(t) >= 3 && (strings.Trim(t, "-") == "" || strings.Trim(t, "*") == "" || strings.Trim(t, "_") == "")
}

func heading(t string) (int, string) {
	n := 0
	for n < len(t) && t[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n < len(t) && t[n] != ' ' {
		return 0, ""
	}
	text := strings.TrimSpace(t[n:])
	if c := strings.TrimRight(text, "#"); c != text && (c == "" || strings.HasSuffix(c, " ")) {
		text = strings.TrimSpace(c)
	}
	return n, text
}

func htmlStart(t string) bool {
	if len(t) < 2 || t[0] != '<' {
		return false
	}
	c := t[1]
	if c == '!' || c == '?' || c == '/' {
		return true
	}
	i := 1
	for i < len(t) && (t[i] == '-' || t[i] < utf8.RuneSelf && (unicode.IsLetter(rune(t[i])) || unicode.IsDigit(rune(t[i])))) {
		i++
	}
	return i > 1 && (i == len(t) || t[i] == ' ' || t[i] == '>' || t[i] == '/')
}

func (m *mdReader) blocks(lines []string, quote bool, depth int) {
	var para []string
	var item *Item
	end := func() {
		if len(para) > 0 {
			m.cur = Block{Quote: quote, List: item}
			m.inline(strings.Join(para, "\n"))
			m.flush()
			para = nil
		}
		item = nil
	}
	for i := 0; i < len(lines); i++ {
		line := strings.ReplaceAll(lines[i], "\t", "    ")
		t := strings.TrimLeft(line, " ")
		switch {
		case t == "":
			end()
			continue
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			end()
			n := len(t) - len(strings.TrimLeft(t, t[:1]))
			fence := t[:n]
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimLeft(lines[i], " "), fence); i++ {
				code = append(code, lines[i])
			}
			m.cur = Block{Quote: quote}
			m.cur.Runs = []Run{{Text: strings.Join(code, "\n"), Code: true}}
			m.started = true
			m.flush()
			continue
		case t[0] == '>':
			end()
			m.lists = nil
			var inner []string
			for ; i < len(lines); i++ {
				u := strings.TrimLeft(lines[i], " ")
				if !strings.HasPrefix(u, ">") {
					break
				}
				inner = append(inner, strings.TrimPrefix(u[1:], " "))
			}
			i--
			if depth < maxDepth {
				m.blocks(inner, true, depth+1)
			} else {
				m.drop("content over the nesting limit")
			}
			continue
		case htmlStart(t):
			end()
			m.drop("raw HTML")
			for i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" {
				i++
			}
			continue
		case thematicBreak(t):
			end()
			m.drop("thematic breaks")
			continue
		}
		if n, text := heading(t); n > 0 {
			end()
			m.lists = nil
			m.cur = Block{Heading: n, Quote: quote}
			m.inline(text)
			m.flush()
			continue
		}
		if indent, ordered, text, ok := listItem(line); ok {
			end()
			for len(m.lists) > 0 && indent < m.lists[len(m.lists)-1].indent {
				m.lists = m.lists[:len(m.lists)-1]
			}
			switch {
			case len(m.lists) == 0:
				m.lists = []mdList{{indent, ordered}}
				m.count++
			case indent >= m.lists[len(m.lists)-1].indent+2 && len(m.lists) < 9:
				m.lists = append(m.lists, mdList{indent, ordered})
			case m.lists[len(m.lists)-1].ordered != ordered:
				m.lists[len(m.lists)-1].ordered = ordered
				if len(m.lists) == 1 {
					m.count++
				}
			}
			item = &Item{List: m.count - 1, Level: len(m.lists) - 1, Ordered: ordered}
			para = []string{text}
			continue
		}
		if len(para) == 0 && len(line)-len(t) == 0 {
			m.lists = nil
		}
		para = append(para, t)
	}
	end()
}

// inline piece: text, a delimiter run, or a mark that opens or closes a format.
type span struct {
	text        string
	format      Run
	delim       byte
	n           int
	open, close bool
	from, to    []byte // formats opened after and closed before this span
}

// inline reads the text of a paragraph (CommonMark 6).
func (m *mdReader) inline(s string) {
	spans := m.scan(s, Run{}, 0)
	// Match delimiter runs, nearest opener first (CommonMark 6.2).
	var openers []int
	for i := range spans {
		c := &spans[i]
		if c.delim == 0 {
			continue
		}
		for c.close && c.n > 0 {
			j := len(openers) - 1
			for j >= 0 && (spans[openers[j]].delim != c.delim || spans[openers[j]].n == 0) {
				j--
			}
			if j < 0 {
				break
			}
			o := &spans[openers[j]]
			use := 1
			if o.n >= 2 && c.n >= 2 {
				use = 2
			}
			o.n, c.n = o.n-use, c.n-use
			mark := byte('i')
			if use == 2 {
				mark = 'b'
			}
			o.from, c.to = append(o.from, mark), append(c.to, mark)
			openers = openers[:j+1]
			if o.n == 0 {
				openers = openers[:j]
			}
		}
		if c.open && c.n > 0 && len(openers) < 100 {
			openers = append(openers, i)
		}
	}
	bold, italic := 0, 0
	for _, p := range spans {
		for _, k := range p.to {
			if k == 'b' {
				bold--
			} else {
				italic--
			}
		}
		text := p.text
		if p.delim != 0 {
			text = strings.Repeat(string(p.delim), p.n)
		}
		f := p.format
		f.Bold, f.Italic = bold > 0, italic > 0
		for i, line := range strings.Split(text, "\x00") {
			if i > 0 {
				m.lineBreak(f)
			}
			m.text(line, f)
		}
		for _, k := range p.from {
			if k == 'b' {
				bold++
			} else {
				italic++
			}
		}
	}
}

func punct(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }

// scan splits inline content. A hard line break becomes "\x00".
func (m *mdReader) scan(s string, f Run, depth int) []span {
	var spans []span
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			spans = append(spans, span{text: text.String(), format: f})
			text.Reset()
		}
	}
	noCloser := map[int]bool{} // backtick run lengths with no closer ahead
	lastBracket := strings.LastIndex(s, "](")
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && s[i+1] == '\n':
			text.WriteByte(0)
			i += 2
		case c == '\\' && i+1 < len(s) && s[i+1] < utf8.RuneSelf && punct(rune(s[i+1])):
			text.WriteByte(s[i+1])
			i += 2
		case c == '\n':
			t := text.String()
			text.Reset()
			text.WriteString(strings.TrimRight(t, " "))
			if strings.HasSuffix(t, "  ") {
				text.WriteByte(0)
			} else {
				text.WriteByte(' ')
			}
			i++
		case c == 0:
			i++
		case c == '`':
			n := 1
			for i+n < len(s) && s[i+n] == '`' {
				n++
			}
			end := -1
			for j := i + n; !noCloser[n] && j < len(s); j++ {
				if s[j] != '`' {
					continue
				}
				k := 1
				for j+k < len(s) && s[j+k] == '`' {
					k++
				}
				if k == n {
					end = j
					break
				}
				j += k - 1
			}
			if end < 0 {
				noCloser[n] = true
				text.WriteString(s[i : i+n])
				i += n
				break
			}
			flush()
			code := strings.ReplaceAll(s[i+n:end], "\n", " ")
			if len(code) > 1 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.Trim(code, " ") != "" {
				code = code[1 : len(code)-1]
			}
			g := f
			g.Code = true
			spans = append(spans, span{text: code, format: g})
			i = end + n
		case (c == '[' || c == '!' && i+1 < len(s) && s[i+1] == '[') && i < lastBracket:
			image := c == '!'
			start := i + 1
			if image {
				start++
			}
			label, url, next, ok := linkAt(s, start)
			if !ok || depth > 2 {
				text.WriteByte(c)
				i++
				break
			}
			flush()
			g := f
			if image {
				m.drop("images")
			} else {
				m.link(&g, url)
			}
			spans = append(spans, m.scan(label, g, depth+1)...)
			i = next
		case c == '<':
			j := strings.IndexByte(s[i:], '>')
			if j < 0 || !htmlStart(s[i:i+j+1]) && !strings.Contains(s[i:i+j], ":") {
				text.WriteByte(c)
				i++
				break
			}
			inner := s[i+1 : i+j]
			if strings.Contains(inner, ":") && !strings.ContainsAny(inner, " <\n") {
				flush()
				g := f
				m.link(&g, inner)
				spans = append(spans, span{text: inner, format: g})
			} else {
				m.drop("raw HTML")
			}
			i += j + 1
		case c == '*' || c == '_':
			n := 1
			for i+n < len(s) && s[i+n] == c {
				n++
			}
			before, after := ' ', ' '
			if i > 0 {
				before, _ = utf8.DecodeLastRuneInString(s[:i])
			}
			if i+n < len(s) {
				after, _ = utf8.DecodeRuneInString(s[i+n:])
			}
			left := !unicode.IsSpace(after) && (!punct(after) || unicode.IsSpace(before) || punct(before))
			right := !unicode.IsSpace(before) && (!punct(before) || unicode.IsSpace(after) || punct(after))
			open, closes := left, right
			if c == '_' {
				open = left && (!right || punct(before))
				closes = right && (!left || punct(after))
			}
			flush()
			spans = append(spans, span{delim: c, n: n, open: open, close: closes, format: f})
			i += n
		default:
			text.WriteByte(c)
			i++
		}
	}
	flush()
	return spans
}

// linkAt reads "label](url "title")" at i.
func linkAt(s string, i int) (label, url string, next int, ok bool) {
	depth, j := 0, i
	for ; j < len(s) && j-i < 1000; j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '[' {
			depth++
		} else if s[j] == ']' {
			if depth == 0 {
				break
			}
			depth--
		}
	}
	if j+1 >= len(s) || s[j] != ']' || s[j+1] != '(' {
		return "", "", 0, false
	}
	label = s[i:j]
	k, depth := j+2, 0
	for ; k < len(s) && k-j < 4000; k++ {
		if s[k] == '(' {
			depth++
		} else if s[k] == ')' {
			if depth == 0 {
				break
			}
			depth--
		}
	}
	if k >= len(s) || s[k] != ')' {
		return "", "", 0, false
	}
	url = strings.TrimSpace(s[j+2 : k])
	if u, _, found := strings.Cut(url, " "); found {
		url = u
	}
	url = strings.TrimSuffix(strings.TrimPrefix(url, "<"), ">")
	return label, url, k + 1, true
}
