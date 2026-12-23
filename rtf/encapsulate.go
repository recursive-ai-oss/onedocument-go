package rtf

import (
	"bytes"
	"html"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/rtftext"
)

// ContentKind says what an RTF file encapsulates.
type ContentKind uint8

const (
	// NotEncapsulated is RTF that was written as RTF.
	NotEncapsulated ContentKind = iota
	// HTMLContent is RTF that carries HTML (\fromhtml1).
	HTMLContent
	// TextContent is RTF that carries plain text (\fromtext).
	TextContent
)

// String returns "none", "html" or "text".
func (k ContentKind) String() string {
	switch k {
	case HTMLContent:
		return "html"
	case TextContent:
		return "text"
	}
	return "none"
}

// Detect tells what data encapsulates, from its first ten tokens
// ([MS-OXRTFEX] 2.2.3.1).
func Detect(data []byte) ContentKind {
	s := NewScanner(data)
	for seen := 0; seen < 10; {
		t, ok := s.Next()
		if !ok {
			break
		}
		switch {
		case t.Kind == Text && isBlank(t.Data):
			continue
		case t.Kind == ControlWord && t.Name == "fromhtml" && t.HasParam && t.Param == 1:
			return HTMLContent
		case t.Kind == ControlWord && t.Name == "fromtext":
			return TextContent
		case t.Kind == ControlWord || t.Kind == GroupStart:
			seen++
		default:
			return NotEncapsulated
		}
	}
	return NotEncapsulated
}

// Deencapsulated is the result of [Deencapsulate].
type Deencapsulated struct {
	// Kind is what was found. Content is empty for [NotEncapsulated].
	Kind    ContentKind
	Content string
	Defects []diag.Defect
}

// hidden are the destinations that hold nothing of the content.
var hidden = map[string]bool{"fonttbl": true, "colortbl": true, "stylesheet": true, "info": true, "pict": true,
	"object": true, "header": true, "headerl": true, "headerr": true, "headerf": true, "footer": true, "footerl": true,
	"footerr": true, "footerf": true, "listtable": true, "listoverridetable": true, "footnote": true, "nonshppict": true}

type deState struct {
	off    bool // inside \htmlrtf
	skip   bool // inside a destination that holds no content
	tag    bool // inside \*\htmltag
	fonts  bool // inside the font table
	font   int
	uc     int
	fresh  bool // nothing but \* has been read in this group
	star   bool
	number bool // the number of \htmltag may follow
}

// Deencapsulate returns the HTML or plain text that data carries
// ([MS-OXRTFEX] 2.2). Line breaks written as \par or \line come back as CRLF.
//
// The errors are those of [Parse].
func Deencapsulate(data []byte, opts ...Option) (Deencapsulated, error) {
	var res Deencapsulated
	c := newConfig(opts)
	if int64(len(data)) > c.lim.MaxPartSize {
		return res, &diag.LimitError{Limit: "MaxPartSize", Max: c.lim.MaxPartSize}
	}
	if !IsRTF(data) {
		return res, diag.NewError(diag.ErrFormat, "rtf.not-rtf", diag.At("", 0), `the input does not start with {\rtf`)
	}
	if res.Kind = Detect(data); res.Kind == NotEncapsulated {
		return res, nil
	}
	s := NewScanner(data, opts...)
	var (
		out             strings.Builder
		text            rtftext.Buffer
		stack           []deState
		ansi            = 1252
		deff, tableFont = 0, 0
		fontPages       = map[int]int{}
	)
	st := deState{font: -1, uc: 1}
	for {
		t, ok := s.Next()
		if !ok {
			break
		}
		visible := !st.skip && (st.tag || !st.off)
		if t.Kind != Text && t.Kind != HexByte {
			if s := text.Take(); visible {
				out.WriteString(s)
			}
		}
		if st.number {
			st.number = false
		}
		fresh := st.fresh
		if t.Kind != Text || !isBlank(t.Data) {
			st.fresh = false
		}
		switch t.Kind {
		case GroupStart:
			text.Boundary()
			stack = append(stack, st)
			st.fresh, st.star = true, false
		case GroupEnd:
			text.Boundary()
			if len(stack) > 0 {
				st = stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				st.fresh = false
			}
		case ControlSymbol:
			if fresh && t.Name == "*" {
				st.fresh, st.star = true, true
				continue
			}
			if fresh && st.star {
				st.skip = true
			}
			if text.Skip() || st.skip || st.off && !st.tag {
				continue
			}
			if v, ok := rtftext.Symbols[t.Name]; ok {
				out.WriteString(v)
			} else if t.Name == "\r" || t.Name == "\n" {
				out.WriteString("\r\n")
			}
		case Binary:
			text.Skip()
		case HexByte, Text:
			if fresh && st.star && !(t.Kind == Text && isBlank(t.Data)) {
				st.skip = true
			}
			if st.skip || st.fonts {
				continue
			}
			cp := ansi
			if !st.tag {
				font := st.font
				if font < 0 {
					font = deff
				}
				if p, ok := fontPages[font]; ok {
					cp = p
				}
			}
			if t.Kind == HexByte {
				text.Bytes(cp, []byte{byte(t.Param)})
			} else {
				for line := range bytes.SplitSeq(t.Data, []byte{'\n'}) {
					if line = bytes.Trim(line, "\r"); len(line) > 0 {
						text.Bytes(cp, line)
					}
				}
			}
			if st.off && !st.tag {
				text.Take()
			}
		case ControlWord:
			n := int(t.Param)
			if fresh {
				switch {
				case t.Name == "htmltag" && st.star && res.Kind == HTMLContent:
					st.tag = true
					continue
				case t.Name == "ud": // the Unicode copy of \upr
				case st.star || hidden[t.Name] || t.Name == "upr":
					if t.Name == "upr" {
						// Its first part is the ANSI copy, which the
						// second replaces.
						st.skip = false
						continue
					}
					st.skip = true
					st.fonts = t.Name == "fonttbl"
				}
			}
			if text.SkipWord(t.Name) {
				continue
			}
			if st.fonts {
				switch t.Name {
				case "f":
					tableFont = n
				case "fcharset":
					if cp, ok := rtftext.CharsetCodePage(n); ok && len(fontPages) < 10_000 {
						if _, has := fontPages[tableFont]; !has {
							fontPages[tableFont] = cp
						}
					}
				case "cpg":
					if len(fontPages) < 10_000 {
						fontPages[tableFont] = n
					}
				}
				continue
			}
			switch t.Name {
			case "ansicpg":
				ansi = n
			case "deff":
				deff = n
			case "htmlrtf":
				st.off = !t.HasParam || n != 0
			case "f":
				st.font = n
			case "plain":
				st.font = -1
			case "uc":
				if t.HasParam {
					st.uc = n
				}
			case "u":
				text.Unicode(n, st.uc)
				if st.skip || st.off && !st.tag {
					text.Take()
				}
			default:
				if st.skip || st.off && !st.tag {
					continue
				}
				if t.Name == "par" || t.Name == "line" {
					out.WriteString("\r\n")
				} else if v, ok := rtftext.Words[t.Name]; ok {
					out.WriteString(v)
				}
			}
		}
	}
	if err := s.Err(); err != nil {
		return Deencapsulated{}, err
	}
	if !st.skip && (st.tag || !st.off) {
		out.WriteString(text.Flush())
	}
	res.Content, res.Defects = out.String(), s.Defects()
	if len(stack) > 0 {
		res.Defects = append(res.Defects, diag.Defect{Code: "rtf.unclosed-group", Severity: diag.Repaired, Message: "the input ends inside a group"})
	}
	return res, nil
}

// writeExact writes text so that de-encapsulation returns exactly it: CRLF as
// the word given, and a lone line feed or carriage return as a byte.
func writeExact(w *Writer, s, lineWord string) {
	for len(s) > 0 {
		i := strings.IndexAny(s, "\r\n")
		if i < 0 {
			w.Text(s)
			return
		}
		w.Text(s[:i])
		if strings.HasPrefix(s[i:], "\r\n") {
			w.Word(lineWord)
			w.Newline()
			s = s[i+2:]
		} else {
			w.Hex(s[i])
			s = s[i+1:]
		}
	}
}

func encapsulationHeader(w *Writer, mark string, param bool) {
	w.OpenGroup()
	w.WordParam("rtf", 1)
	w.Word("ansi")
	w.WordParam("ansicpg", 1252)
	if param {
		w.WordParam(mark, 1)
	} else {
		w.Word(mark)
	}
	w.WordParam("deff", 0)
	w.OpenGroup()
	w.Word("fonttbl")
	for i, f := range [...][2]string{{"fswiss", "Arial"}, {"fmodern", "Courier New"}} {
		w.OpenGroup()
		w.WordParam("f", i)
		w.Word(f[0])
		w.WordParam("fcharset", 0)
		w.Text(f[1] + ";")
		w.CloseGroup()
	}
	w.CloseGroup()
	w.Newline()
	w.WordParam("uc", 1)
	w.Word("pard")
	w.Word("plain")
}

// EncapsulateText returns RTF that carries plain text ([MS-OXRTFEX] 2.1.3.3).
// [Deencapsulate] gives the text back exactly.
func EncapsulateText(text string) []byte {
	var b bytes.Buffer
	w := NewWriter(&b)
	encapsulationHeader(w, "fromtext", false)
	w.WordParam("f", 1)
	w.WordParam("fs", 20)
	writeExact(w, text, "par")
	w.Close() // a bytes.Buffer does not fail
	return b.Bytes()
}

// EncapsulateHTML returns RTF that carries an HTML document or fragment
// ([MS-OXRTFEX] 2.1.3): markup stands in \*\htmltag destinations and text as
// RTF text, so that a reader that knows only RTF shows the words and rough
// paragraphs. [Deencapsulate] gives the HTML back exactly. The HTML is carried
// as it is, scripts included: what displays it has to treat it as untrusted.
func EncapsulateHTML(document string) []byte {
	var b bytes.Buffer
	w := NewWriter(&b)
	encapsulationHeader(w, "fromhtml", true)
	w.WordParam("f", 0)
	w.WordParam("fs", 24)
	tag := func(s string) {
		w.OpenDestination("htmltag")
		w.buf = append(w.buf, '6', '4', ' ')
		w.word = false
		writeExact(w, s, "par")
		w.CloseGroup()
	}
	// rendered writes what only an RTF reader sees.
	rendered := func(f func()) {
		w.Word("htmlrtf")
		f()
		w.WordParam("htmlrtf", 0)
	}
	text := func(s string) {
		for len(s) > 0 {
			i := strings.IndexAny(s, "&\r\n")
			if i < 0 {
				w.Text(s)
				return
			}
			w.Text(s[:i])
			s = s[i:]
			if s[0] != '&' {
				n := 1
				if strings.HasPrefix(s, "\r\n") {
					n = 2
				}
				tag(s[:n])
				rendered(func() { w.plain(' ') })
				s = s[n:]
				continue
			}
			if j := strings.IndexByte(s[:min(len(s), 40)], ';'); j > 1 {
				if v := html.UnescapeString(s[:j+1]); v != s[:j+1] {
					tag(s[:j+1])
					rendered(func() { w.Text(v) })
					s = s[j+1:]
					continue
				}
			}
			w.Text("&")
			s = s[1:]
		}
	}
	head := false
	for len(document) > 0 {
		if document[0] != '<' || !startsMarkup(document) {
			i := 1
			for i < len(document) && !(document[i] == '<' && startsMarkup(document[i:])) {
				i++
			}
			if head {
				tag(document[:i])
			} else {
				text(document[:i])
			}
			document = document[i:]
			continue
		}
		n, name, closing := markupLength(document)
		switch {
		case name == "head":
			head = !closing
		case name == "body":
			head = false
		case !closing && (name == "style" || name == "script" || name == "title" || name == "textarea"):
			// Their content is not text of the page.
			if i := indexFold(document[n:], "</"+name); i >= 0 {
				n += i
			} else {
				n = len(document)
			}
		}
		tag(document[:n])
		document = document[n:]
		if name == "br" || closing && (name == "p" || name == "div" || name == "li" || name == "tr" || len(name) == 2 && name[0] == 'h' && isDigit(name[1])) {
			rendered(func() { w.Word("par") })
		}
	}
	w.Close() // a bytes.Buffer does not fail
	return b.Bytes()
}

func startsMarkup(s string) bool {
	return len(s) > 1 && (isLetter(s[1]) || s[1] == '/' || s[1] == '!' || s[1] == '?')
}

// markupLength returns how long the tag or comment at the start of s is, its
// lower-case name and whether it is an end tag.
func markupLength(s string) (n int, name string, closing bool) {
	if strings.HasPrefix(s, "<!--") {
		if i := strings.Index(s[4:], "-->"); i >= 0 {
			return i + 7, "", false
		}
		return len(s), "", false
	}
	i := 1
	if i < len(s) && s[i] == '/' {
		closing, i = true, i+1
	}
	start := i
	for i < len(s) && (isLetter(s[i]) || isDigit(s[i])) {
		i++
	}
	name = strings.ToLower(s[start:i])
	for quote := byte(0); i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case (c == '"' || c == '\'') && s[i-1] == '=':
			quote = c
		case c == '>':
			return i + 1, name, closing
		}
	}
	return len(s), name, closing
}

// indexFold is strings.Index without regard to the case of ASCII letters.
func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i] == sub[0] && strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}
