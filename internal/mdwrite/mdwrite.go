// Package mdwrite writes the block tree of package flow as Markdown. Every
// value that comes from a file is escaped for the place it is written to, so
// that text never turns into markup; this is the only place such values enter
// the output.
package mdwrite

import (
	"bufio"
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/flow"
	"recursiveai.org/go/onedocument/internal/safeout"
)

// Image is a picture offered to a sink.
type Image struct {
	// Name is a file name such as "image1.png", not used twice in one file.
	Name        string
	ContentType string
	Data        []byte
}

// Config is what the options of a writer set.
type Config struct {
	IncludeHidden bool
	Sink          func(Image) (address string, ok bool)
	LocalLinks    bool
}

// Apply sets in c what the option o of a writer says. The public package that
// declares the options sets it.
var Apply func(o any, c *Config)

// NewConfig applies the options.
func NewConfig[O any](opts []O) Config {
	var c Config
	for _, o := range opts {
		Apply(o, &c)
	}
	return c
}

type writer struct {
	w      *bufio.Writer
	c      Config
	d      *flow.Document
	loss   *diag.LossReport
	images int
	slugs  map[string]string // anchor name to the slug of its heading
	wrote  bool
}

// Write writes d. Losses it finds are added to loss.
func Write(out io.Writer, d *flow.Document, c Config, loss *diag.LossReport) error {
	w := &writer{w: bufio.NewWriter(out), c: c, d: d, loss: loss, slugs: map[string]string{}}
	w.headingSlugs(d.Blocks, map[string]int{})
	w.frontMatter()
	w.blocks(d.Blocks, "")
	for i, n := range d.Notes {
		label := "[^" + strconv.Itoa(i+1) + "]: "
		var buf strings.Builder
		inner := &writer{w: bufio.NewWriter(&buf), c: c, d: d, loss: loss, slugs: w.slugs, images: w.images}
		inner.blocks(n.Blocks, "")
		inner.w.Flush() // a strings.Builder does not fail
		w.images = inner.images
		text := strings.TrimRight(buf.String(), "\n")
		if i == 0 && w.wrote {
			w.s("\n")
		}
		// Where footnotes are not known, the definition of a note reads as a link
		// reference definition (CommonMark 4.7) if its first line is one word, or
		// a word and a title. A word that may not be followed as an address gets
		// a zero width space before it.
		line, _, _ := strings.Cut(text, "\n")
		if fields := strings.Fields(line); len(fields) == 1 || len(fields) > 1 && strings.IndexByte(`"'(`, fields[1][0]) >= 0 {
			if _, ok := safeout.Link(unescape(fields[0]), w.c.LocalLinks); !ok {
				label += "\u200b"
			}
		}
		w.s(label, strings.ReplaceAll(text, "\n", "\n    "), "\n")
		w.wrote = true
	}
	return w.w.Flush()
}

func (w *writer) s(parts ...string) {
	for _, p := range parts {
		w.w.WriteString(p) // the error is returned by Flush
	}
}

func (w *writer) lose(name string, message string) {
	w.loss.Add("markdown."+name, diag.Omitted, diag.Location{}, message)
}

// Slug is the anchor GitHub gives a heading of this text.
func Slug(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case r == ' ' || r == '-':
			b.WriteByte('-')
		case r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Unique makes a slug unlike those seen before.
func Unique(slug string, seen map[string]int) string {
	n := seen[slug]
	seen[slug] = n + 1
	if n == 0 {
		return slug
	}
	return Unique(slug+"-"+strconv.Itoa(n), seen)
}

func (w *writer) headingSlugs(list []*flow.Block, seen map[string]int) {
	for _, b := range list {
		if b.Kind == flow.Paragraph && b.Heading > 0 {
			slug := Unique(Slug(b.PlainText()), seen)
			for _, in := range b.Inlines {
				if in.Kind == flow.Anchor {
					w.slugs[in.Text] = slug
				}
			}
		}
		w.headingSlugs(b.Blocks, seen)
	}
}

func (w *writer) frontMatter() {
	d := w.d
	fields := [][2]string{{"title", d.Title}, {"author", d.Author}, {"subject", d.Subject}, {"description", d.Description},
		{"keywords", d.Keywords}}
	open := false
	for _, f := range fields {
		if strings.TrimSpace(f[1]) == "" {
			continue
		}
		if !open {
			w.s("---\n")
			open = true
		}
		w.s(f[0], ": ", yaml(f[1]), "\n")
	}
	if open {
		w.s("---\n")
		w.wrote = true
	}
}

// unescape removes backslash escapes, as a reader of a destination does.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] < 0x80 && punct(rune(s[i+1])) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// yaml writes a value of one line. Where it holds anything that YAML or a
// reader that takes front matter as Markdown would act on, it is quoted and
// those characters are written as escapes.
func yaml(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r < ' ' || r == 0x85 || r == 0x2028 || r == 0x2029 }), " ")
	s = strings.TrimSpace(s)
	const special = "<>&[]`\\\"*_~|#{}!%@$"
	if !strings.ContainsAny(s, special) && !strings.Contains(s, ": ") && !strings.HasPrefix(s, "'") &&
		!strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "?") && !strings.HasSuffix(s, ":") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '<', '>', '&', '[', ']', '`', '*', '_', '~', '|', '$':
			const hex = "0123456789ABCDEF"
			b.WriteString(`\u00`)
			b.WriteByte(hex[r>>4])
			b.WriteByte(hex[r&15])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// block writes lines, the first after first and the others after rest, apart
// from the block before unless tight.
func (w *writer) block(text, first, rest string, tight bool) {
	if w.wrote && !tight {
		w.s(strings.TrimRight(rest, " "), "\n")
	}
	w.wrote = true
	for i, line := range strings.Split(text, "\n") {
		p := rest
		if i == 0 {
			p = first
		}
		if line == "" {
			p = strings.TrimRight(p, " ")
		}
		w.s(p, line, "\n")
	}
}

type level struct {
	list    int
	ordered bool
	marker  string // "-" or "*", "." or ")"
	width   int    // of the marker and its space
}

// blocks writes a sequence of blocks after prefix.
func (w *writer) blocks(list []*flow.Block, prefix string) {
	var levels []level
	quote := 0
	// previous keeps the markers of the list just ended, so that a list that
	// follows it directly does not read as its continuation.
	var previous []level
	tight := false
	for i := 0; i < len(list); i++ {
		b := list[i]
		if b.Kind == flow.Paragraph && b.Empty() && !b.Code && (b.List == nil || b.List.Continued) {
			continue
		}
		q := 0
		if b.Kind == flow.Paragraph {
			q = min(b.Quote, 16)
		}
		if q != quote {
			if w.wrote {
				w.s(strings.TrimRight(prefix+strings.Repeat("> ", min(q, quote)), " "), "\n")
				w.wrote = false
			}
			quote, levels, previous, tight = q, nil, nil, false
		}
		p := prefix + strings.Repeat("> ", quote)
		if b.Kind == flow.Paragraph && b.List != nil {
			it := b.List
			n := min(max(it.Level, 0), len(levels))
			if it.Continued {
				n = min(n+1, len(levels))
				indent := 0
				for _, l := range levels[:n] {
					indent += l.width
				}
				in := p + strings.Repeat(" ", indent)
				if b.Code {
					i = w.code(list, i, in, in)
				} else {
					w.block(w.paragraph(b), in, in, false)
				}
				tight = false
				continue
			}
			indent := 0
			for _, l := range levels[:n] {
				indent += l.width
			}
			var l level
			if n < len(levels) && levels[n].list == it.List && levels[n].ordered == it.Ordered {
				l = levels[n]
			} else {
				l = level{list: it.List, ordered: it.Ordered, marker: "-"}
				if it.Ordered {
					l.marker = "."
				}
				var before *level
				if n < len(levels) {
					before = &levels[n]
				} else if n < len(previous) {
					before = &previous[n]
				}
				// Nor can one that starts elsewhere than at 1 interrupt a paragraph
				// (CommonMark 5.2).
				tight = tight && (!it.Ordered || it.Number == 1)
				if before != nil && before.ordered == it.Ordered && before.list != it.List && before.marker == l.marker {
					l.marker = map[string]string{"-": "*", ".": ")"}[l.marker]
				}
			}
			marker := l.marker + " "
			if it.Ordered {
				marker = strconv.Itoa(max(0, min(it.Number, 999_999_999))) + l.marker + " "
			}
			l.width = len(marker)
			levels = append(levels[:n], l)
			previous = append(previous[:0], levels...)
			first := p + strings.Repeat(" ", indent) + marker
			rest := p + strings.Repeat(" ", indent+len(marker))
			switch {
			case b.Code:
				// After a task marker a fence would be text, and the code Markdown.
				if it.Task != 0 {
					w.lose("formatting", "a task marker before code is left out")
				}
			case it.Task == 1:
				first += "[ ] "
			case it.Task == 2:
				first += "[x] "
			}
			if b.Code {
				i = w.code(list, i, first, rest)
			} else {
				text := w.paragraph(b)
				for glyph, box := range map[string]string{"\u2610": "[ ]", "\u2612": "[x]"} {
					if t, ok := strings.CutPrefix(text, glyph); ok && it.Task == 0 {
						text = box + " " + strings.TrimLeft(t, " ")
					}
				}
				w.block(text, first, rest, tight)
			}
			tight = true
			continue
		}
		levels, previous, tight = nil, nil, false
		switch b.Kind {
		case flow.Paragraph:
			switch {
			case b.Code:
				i = w.code(list, i, p, p)
			case b.Heading > 0:
				text := w.paragraph(b)
				if strings.HasSuffix(text, "#") {
					text = text[:len(text)-1] + "\\#" // not a closing sequence (4.2)
				}
				w.block(strings.Repeat("#", min(b.Heading, 6))+" "+text, p, p, false)
			default:
				w.block(w.paragraph(b), p, p, false)
			}
		case flow.Rule:
			w.block("***", p, p, false)
		case flow.Table:
			if t := w.table(b.Table); t != "" {
				w.block(t, p, p, false)
			}
		case flow.Section, flow.Aside:
			w.blocks(b.Blocks, p)
		}
	}
}

// code writes the fenced block of the code paragraphs from i on and returns
// the index of the last one.
func (w *writer) code(list []*flow.Block, i int, first, rest string) int {
	b := list[i]
	var text strings.Builder
	for {
		for _, in := range list[i].Inlines {
			switch in.Kind {
			case flow.Text, flow.Math:
				text.WriteString(in.Text)
			case flow.Break:
				text.WriteByte('\n')
			}
		}
		next := i + 1
		if next >= len(list) || list[next].Kind != flow.Paragraph || !list[next].Code || list[next].Quote != b.Quote ||
			!sameItem(b.List, list[next].List) {
			break
		}
		text.WriteByte('\n')
		i = next
	}
	body := strings.ReplaceAll(strings.ReplaceAll(text.String(), "\r\n", "\n"), "\r", "\n")
	body = strings.TrimSuffix(body, "\n")
	// The fence is longer than any run of backticks inside.
	fence := strings.Repeat("`", max(3, longestRun(body, '`')+1))
	w.block(fence+"\n"+body+"\n"+fence, first, rest, false)
	return i
}

// sameItem reports whether a block at next goes on where one at first stands.
func sameItem(first, next *flow.Item) bool {
	if first == nil || next == nil {
		return first == next
	}
	return next.Continued && next.List == first.List && next.Level == first.Level
}

func longestRun(s string, c byte) int {
	longest, n := 0, 0
	for i := range len(s) {
		if s[i] == c {
			n++
			longest = max(longest, n)
		} else {
			n = 0
		}
	}
	return longest
}

// Escaping.

// lineStart reports the text that would open a block at the start of a line.
func lineStart(s string) int {
	if s == "" {
		return -1
	}
	switch s[0] {
	case '#', '+', '-', '=', ':':
		return 0
	}
	i := 0
	for i < len(s) && i < 10 && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i > 0 && i < len(s) && (s[i] == '.' || s[i] == ')') {
		return i
	}
	return -1
}

// escape writes text so that Markdown reads it as text, and so that readers
// with TeX math find none: a dollar sign is escaped, and no "\]" or "\(" is
// written, which some take for the delimiters of a formula. atStart says the
// text begins a line.
func escape(s string, atStart bool) string {
	var b strings.Builder
	if atStart {
		switch {
		case strings.HasPrefix(s, " "):
			b.WriteString("&#32;")
			s = s[1:]
		case strings.HasPrefix(s, "\t"):
			b.WriteString("&#9;")
			s = s[1:]
		}
	}
	at := -1
	if atStart && b.Len() == 0 {
		at = lineStart(s)
	}
	for i, r := range s {
		switch {
		case strings.ContainsRune("\\`*_[<>~|&$", r), i == at:
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\t':
			b.WriteRune(r)
		case r < ' ' || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029:
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// address writes a link destination: what Markdown would read as its end or
// resolve is percent-encoded or escaped. Parentheses that pair up are part of
// a destination (CommonMark 6.3).
func address(u string) string {
	paired := balanced(u)
	var b strings.Builder
	for i := range len(u) {
		switch c := u[i]; {
		case paired && (c == '(' || c == ')'):
			b.WriteByte(c)
		case c <= ' ' || strings.IndexByte("<>()\\\"'`|[]", c) >= 0 || c == 0x7f:
			const hex = "0123456789ABCDEF"
			b.Write([]byte{'%', hex[c>>4], hex[c&15]})
		case c == '&':
			b.WriteString(`\&`)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// balanced reports parentheses that pair up, nested no deeper than readers
// follow them.
func balanced(s string) bool {
	depth := 0
	for i := range len(s) {
		switch s[i] {
		case '(':
			if depth++; depth > 8 {
				return false
			}
		case ')':
			if depth--; depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

func (w *writer) destination(l *flow.Link) string {
	if l.URL == "" {
		if slug, ok := w.slugs[l.Anchor]; ok {
			return "#" + address(slug)
		}
		w.lose("links", "a link to a place that is not a heading is written as its text")
		return ""
	}
	u, ok := safeout.Link(l.URL, w.c.LocalLinks)
	if !ok {
		w.lose("links", "a link with a target that may not be followed is written as its text")
		return ""
	}
	if l.Anchor != "" && !strings.Contains(u, "#") {
		u += "#" + l.Anchor
	}
	return address(u)
}

// Emphasis and links.

const (
	markStrike = 1 << iota
	markBold
	markItalic
)

var delimiters = map[int]string{markStrike: "~~", markBold: "**", markItalic: "*"}

func punct(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }

// inlineWriter builds the text of one paragraph.
type inlineWriter struct {
	out   []byte
	open  []int // marks in the order they were opened
	span  int   // the length of out after the last code span
	note  int   // the length of out after the last reference to a note
	label bool  // the text stands between the brackets of a link
}

func (o *inlineWriter) lineStarts() bool {
	return len(o.out) == 0 || o.out[len(o.out)-1] == '\n'
}

func (o *inlineWriter) last() rune {
	r, _ := utf8.DecodeLastRune(o.out)
	return r
}

// text adds escaped text.
func (o *inlineWriter) text(s string) {
	if s == "" {
		return
	}
	o.out = append(o.out, s...)
}

// escape is [escape] for text at the end of the output.
func (o *inlineWriter) escape(s string, atStart bool) string {
	s = escape(s, atStart)
	if o.label {
		s = closing(s)
	}
	// After the reference of a note a parenthesis would make it a link, and a
	// colon the definition of one, where footnotes are not known.
	if o.note > 0 && o.note == len(o.out) && s != "" && (s[0] == '(' || s[0] == ':') {
		s = "&#" + strconv.Itoa(int(s[0])) + ";" + s[1:]
	}
	return s
}

// closing writes the brackets of text that stands between brackets as
// references, so that they do not end them.
func closing(s string) string { return strings.ReplaceAll(s, "]", "&#93;") }

// reference writes the last character of the output as a numeric reference.
func (o *inlineWriter) reference() {
	r, n := utf8.DecodeLastRune(o.out)
	o.out = append(o.out[:len(o.out)-n], "&#"+strconv.Itoa(int(r))+";"...)
}

// close ends the marks above depth.
func (o *inlineWriter) close(depth int) (closed string) {
	if len(o.open) <= depth {
		return ""
	}
	// White space may not come before a closing delimiter.
	n := len(o.out)
	for n > 0 && (o.out[n-1] == ' ' || o.out[n-1] == '\t') {
		n--
	}
	space := string(o.out[n:])
	o.out = o.out[:n]
	for i := len(o.open) - 1; i >= depth; i-- {
		closed += delimiters[o.open[i]]
	}
	o.out = append(o.out, closed...)
	o.out = append(o.out, space...)
	o.open = o.open[:depth]
	return closed
}

func (w *writer) paragraph(b *flow.Block) string {
	return w.inlines(b.Inlines, b.Heading > 0, false)
}

func marksOf(in *flow.Inline, heading, header bool) int {
	m := 0
	if in.Kind != flow.Text {
		return 0
	}
	if in.Strike {
		m |= markStrike
	}
	if in.Bold && !heading && !header {
		m |= markBold
	}
	if in.Italic && !heading {
		m |= markItalic
	}
	return m
}

func (w *writer) formatting(in *flow.Inline) {
	f := in.Format
	linked := in.Link != nil
	if f.Underline && !linked || f.Vert != 0 || f.Fill != "" || f.Caps || f.SmallCaps ||
		f.Color != "" && !strings.EqualFold(f.Color, w.d.Color) && !linked {
		w.lose("formatting", "underline, colour, highlight, superscript, subscript and capitals are not written")
	}
}

// inlines writes the pieces of a paragraph, or of a table cell, where header
// is set for one of the first row.
func (w *writer) inlines(list []*flow.Inline, heading, header bool) string {
	o := &inlineWriter{}
	for i := 0; i < len(list); {
		link := list[i].Link
		j := i + 1
		for j < len(list) && list[j].Link == link {
			j++
		}
		dest := ""
		if link != nil {
			dest = w.destination(link)
		}
		if dest == "" {
			w.spans(o, list[i:j], heading, header)
			i = j
			continue
		}
		w.spans(o, nil, heading, header) // ends the marks around
		inner := &inlineWriter{label: true}
		w.spans(inner, list[i:j], heading, header)
		w.spans(inner, nil, heading, header)
		label := strings.ReplaceAll(string(inner.out), "\\\n", " ")
		if n := len(o.out); n > 0 && o.out[n-1] == '!' && (n < 2 || o.out[n-2] != '\\') {
			o.out = append(o.out[:n-1], `\!`...)
		}
		if strings.HasPrefix(label, "^") {
			label = `\` + label // not the reference of a footnote
		}
		o.text("[" + label + "](" + dest)
		if link.Title != "" {
			o.text(` "` + strings.ReplaceAll(escape(link.Title, false), `"`, `\"`) + `"`)
		}
		o.text(")")
		i = j
	}
	o.close(0)
	s := strings.TrimRight(string(o.out), " \t\n")
	for strings.HasSuffix(s, "\\") && (len(s)-len(strings.TrimRight(s, "\\")))%2 == 1 {
		s = strings.TrimRight(s[:len(s)-1], " \t\n")
	}
	return s
}

// spans writes pieces that share a link. With no pieces it closes every mark.
func (w *writer) spans(o *inlineWriter, list []*flow.Inline, heading, header bool) {
	if list == nil {
		o.close(0)
		return
	}
	list = w.join(list, heading, header)
	for i := 0; i < len(list); i++ {
		in := list[i]
		switch in.Kind {
		case flow.Break:
			o.close(0)
			if heading {
				o.text(" ")
			} else if !o.lineStarts() {
				o.out = append(bytes.TrimRight(o.out, " \t"), "\\\n"...)
			}
			continue
		case flow.NoteRef:
			o.close(0)
			o.text("[^" + strconv.Itoa(in.Note+1) + "]")
			o.note = len(o.out)
			continue
		case flow.Picture:
			w.picture(o, in.Image)
			continue
		case flow.Math:
			w.lose("equation", "an equation is written as its text")
			o.text(o.escape(in.Text, o.lineStarts()))
			continue
		case flow.Anchor:
			continue
		}
		marks := marksOf(in, heading, header)
		text := in.Text
		// Keep the marks that stay, from the outermost one.
		keep := 0
		for keep < len(o.open) && marks&o.open[keep] != 0 {
			keep++
		}
		blank := strings.TrimLeft(text, " \t") == ""
		if blank {
			// How a space is formatted shows nowhere.
			o.text(o.escape(text, o.lineStarts()))
			continue
		}
		have := 0
		for _, m := range o.open[:keep] {
			have |= m
		}
		closed := o.close(keep)
		lead := text[:len(text)-len(strings.TrimLeft(text, " \t"))]
		rest := text[len(lead):]
		if lead != "" {
			o.text(o.escape(lead, o.lineStarts()))
		}
		opening := ""
		for _, m := range []int{markStrike, markBold, markItalic} {
			if marks&m != 0 && have&m == 0 {
				opening += delimiters[m]
				o.open = append(o.open, m)
			}
		}
		var body string
		if in.Mono && !heading {
			body = codeSpan(rest)
		} else {
			body = o.escape(rest, o.lineStarts() && opening == "")
		}
		if closed != "" && !bytes.HasSuffix(o.out, []byte(" ")) {
			switch first, _ := utf8.DecodeRuneInString(body); {
			case opening != "" && opening[0] == closed[len(closed)-1]:
				o.text("<!-- -->") // the two runs would read as one
			case opening == "" && !punct(first) && !unicode.IsSpace(first) && punct(lastBefore(o.out, closed)):
				// A delimiter after punctuation closes only before a space or
				// punctuation: write the letter as a reference.
				body = "&#" + strconv.Itoa(int(first)) + ";" + body[utf8.RuneLen(first):]
			}
		}
		if opening != "" {
			if first, _ := utf8.DecodeRuneInString(body); punct(first) && len(o.out) > 0 {
				if last := o.last(); !unicode.IsSpace(last) && !punct(last) {
					o.reference()
				}
			}
			o.text(opening)
		}
		if in.Mono && !heading {
			// Two code spans with nothing between them would share their fences,
			// and leave the code of one outside.
			if o.span > 0 && o.span == len(o.out) {
				o.text("<!-- -->")
			}
			o.text(body)
			o.span = len(o.out)
			continue
		}
		o.text(body)
	}
}

// join makes one piece of neighbouring text that is written alike, so that no
// code span or line opener is split across two.
func (w *writer) join(list []*flow.Inline, heading, header bool) []*flow.Inline {
	var out []*flow.Inline
	var text strings.Builder
	var first *flow.Inline
	flush := func() {
		if first != nil {
			joined := *first
			joined.Text = text.String()
			out = append(out, &joined)
			first = nil
			text.Reset()
		}
	}
	for _, in := range list {
		switch {
		case in.Kind == flow.Anchor || in.Kind == flow.Text && in.Text == "":
			continue
		case in.Kind == flow.Text:
			w.formatting(in)
			if first != nil && (first.Mono != in.Mono || marksOf(first, heading, header) != marksOf(in, heading, header)) {
				flush()
			}
			if first == nil {
				first = in
			}
			text.WriteString(in.Text)
			continue
		}
		flush()
		out = append(out, in)
	}
	flush()
	return out
}

// lastBefore is the character before the closing delimiters just written.
func lastBefore(out []byte, closed string) rune {
	i := bytes.LastIndex(out, []byte(closed))
	if i < 0 {
		return ' '
	}
	r, _ := utf8.DecodeLastRune(out[:i])
	return r
}

func codeSpan(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' && r != '\t' || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, s)
	fence := strings.Repeat("`", longestRun(s, '`')+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") || strings.HasPrefix(s, " ") && strings.HasSuffix(s, " ") {
		s = " " + s + " "
	}
	return fence + s + fence
}

func (w *writer) picture(o *inlineWriter, img *flow.Image) {
	if img == nil {
		return
	}
	if len(img.Data) == 0 || img.Ext == "" {
		w.lose("image", "a picture without data is written as its description")
		o.text(o.escape(img.Alt, o.lineStarts()))
		return
	}
	w.images++
	name := "image" + strconv.Itoa(w.images) + "." + img.Ext
	dest := ""
	if w.c.Sink != nil {
		if u, ok := w.c.Sink(Image{Name: name, ContentType: img.ContentType, Data: img.Data}); ok {
			dest = address(u)
		}
	}
	if dest == "" {
		dest = "media/" + name
		w.lose("image-bytes", "the bytes of pictures are not written without a sink")
	}
	o.text("![" + closing(escape(img.Alt, false)) + "](" + dest + ")")
}

// Tables.

func (w *writer) cellText(c *flow.Cell, header bool) string {
	var parts []string
	var walk func(list []*flow.Block, depth int)
	walk = func(list []*flow.Block, depth int) {
		for _, b := range list {
			switch b.Kind {
			case flow.Paragraph:
				if t := w.inlines(b.Inlines, false, header); t != "" {
					parts = append(parts, t)
				}
			case flow.Table:
				w.lose("nested-table", "a table inside a cell is written as its text")
				for r := range b.Table.All() {
					for _, c := range r.Cells {
						if depth < 16 {
							walk(c.Blocks, depth+1)
						}
					}
				}
			}
		}
	}
	walk(c.Blocks, 0)
	s := strings.ReplaceAll(strings.Join(parts, " "), "\\\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	// Every pipe ends a cell unless a backslash stands before it, inside code
	// too (GFM 4.10).
	var b strings.Builder
	slashes := 0
	for i := range len(s) {
		if s[i] == '|' && slashes%2 == 0 {
			b.WriteByte('\\')
		}
		if s[i] == '\\' {
			slashes++
		} else {
			slashes = 0
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (w *writer) table(t *flow.Grid) string {
	columns := 0
	if t.Make != nil {
		columns = len(t.Widths) // counting would make every row twice
	}
	for _, r := range t.Rows {
		for _, c := range r.Cells {
			columns = max(columns, c.Column+max(c.ColSpan, 1))
		}
	}
	columns = min(columns, 1000)
	if columns == 0 {
		return ""
	}
	align := make([]string, columns)
	numbers := make([]int, columns) // 1: numbers only, -1: something else
	rows := make([][]string, 0, len(t.Rows))
	for r := range t.All() {
		i := len(rows)
		rows = append(rows, make([]string, columns))
		for _, c := range r.Cells {
			if c.Column < 0 || c.Column >= columns {
				continue
			}
			if c.ColSpan > 1 || c.RowSpan > 1 {
				w.lose("merged-cells", "merged cells are written as their first cell")
			}
			text := w.cellText(c, i == 0)
			rows[i][c.Column] = text
			if i == 0 || text == "" {
				continue
			}
			if !c.Numeric {
				numbers[c.Column] = -1
			} else if numbers[c.Column] == 0 {
				numbers[c.Column] = 1
			}
			if align[c.Column] == "" && len(c.Blocks) > 0 {
				align[c.Column] = c.Blocks[0].Props.Align
			}
		}
	}
	var b strings.Builder
	line := func(cells []string) {
		b.WriteString("|")
		for _, c := range cells {
			b.WriteString(" " + c + " |")
		}
		b.WriteString("\n")
	}
	if len(rows) == 0 {
		return "" // abandoned before the first row was made
	}
	line(rows[0])
	rule := make([]string, columns)
	for i := range rule {
		switch {
		case align[i] == "center":
			rule[i] = ":---:"
		case align[i] == "right" || numbers[i] == 1:
			rule[i] = "---:"
		case align[i] == "left":
			rule[i] = ":---"
		default:
			rule[i] = "---"
		}
	}
	line(rule)
	for _, r := range rows[1:] {
		line(r)
	}
	return strings.TrimSuffix(b.String(), "\n")
}
