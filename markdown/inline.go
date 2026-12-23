package markdown

import (
	"html"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The inlines are read with the delimiter stack of CommonMark 6.2 and the
// bracket stack of 6.3.

type reference struct{ destination, title string }

const asciiPunctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

func isPunctuation(c byte) bool { return strings.IndexByte(asciiPunctuation, c) >= 0 }

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func hexValue(c byte) int {
	switch {
	case c <= '9':
		return int(c - '0')
	case c >= 'a':
		return int(c-'a') + 10
	}
	return int(c-'A') + 10
}

var entityStart = regexp.MustCompile(`^&(?:#[xX][0-9a-fA-F]{1,6}|#[0-9]{1,7}|[A-Za-z][A-Za-z0-9]{1,31});`)

// entity reads the character reference at the start of s.
func entity(s string) (string, int) {
	m := entityStart.FindString(s)
	if m == "" {
		return "", 0
	}
	if m[1] == '#' {
		digits, base := m[2:len(m)-1], 10
		if digits[0] == 'x' || digits[0] == 'X' {
			digits, base = digits[1:], 16
		}
		n := 0
		for i := range len(digits) {
			n = n*base + hexValue(digits[i])
		}
		if n == 0 || n > unicode.MaxRune || n >= 0xD800 && n < 0xE000 {
			n = utf8.RuneError
		}
		return string(rune(n)), len(m)
	}
	// The standard library knows the names HTML does. It also reads some
	// without their semicolon, which Markdown does not.
	v := html.UnescapeString(m)
	if v == m || strings.HasSuffix(v, ";") && m != "&semi;" {
		return "", 0
	}
	return v, len(m)
}

// unescapeString resolves backslash escapes and character references.
func unescapeString(s string) string {
	if !strings.ContainsAny(s, "\\&") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\' && i+1 < len(s) && isPunctuation(s[i+1]):
			b.WriteByte(s[i+1])
			i += 2
		case s[i] == '&':
			if v, n := entity(s[i:]); n > 0 {
				b.WriteString(v)
				i += n
			} else {
				b.WriteByte('&')
				i++
			}
		default:
			b.WriteByte(s[i])
			i++
		}
	}
	return b.String()
}

// foldLabel is the form in which labels compare (CommonMark 6.3): case folded,
// white space collapsed.
func foldLabel(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.NewReplacer("ß", "ss", "ẞ", "ss").Replace(s)
	return strings.ToUpper(strings.ToLower(s))
}

// labelAt reads a link label at the start of s, brackets included.
func labelAt(s string) (string, int) {
	if len(s) < 2 || s[0] != '[' {
		return "", 0
	}
	for i := 1; i < len(s) && i <= 1001; i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			return "", 0
		case ']':
			return s[1:i], i + 1
		}
	}
	return "", 0
}

// footnoteLabel reads "[^label]".
func footnoteLabel(s string) (string, int) {
	label, n := labelAt(s)
	if n == 0 || len(label) < 2 || label[0] != '^' || strings.ContainsAny(label, " \t\n") {
		return "", 0
	}
	return label[1:], n
}

type inline struct {
	s    string
	pos  int
	p    *parser
	node *Node // the block being read

	delims   *delimiter
	brackets *bracket
	runs     int // delimiter runs read

	// linkAt is where the text of the last link began: no bracket before it
	// opens another (CommonMark 6.3).
	linkAt int

	ticks map[int][]int // where each length of backtick run starts
	// no holds, for a closer that was looked for, the position after which
	// there is none.
	no map[string]int
}

type delimiter struct {
	node              *Node
	c                 byte
	count, original   int
	canOpen, canClose bool
	seq               int // the order in which runs were read
	prev, next        *delimiter
}

type bracket struct {
	node         *Node
	image        bool
	bracketAfter bool
	pos          int // after the bracket
	delims       *delimiter
	prev         *bracket
}

// skipSpaces passes spaces, tabs and at most one line ending.
func (in *inline) skipSpaces() {
	seen := false
	for in.pos < len(in.s) {
		switch in.s[in.pos] {
		case ' ', '\t':
		case '\n':
			if seen {
				return
			}
			seen = true
		default:
			return
		}
		in.pos++
	}
}

// closer finds the next c that no backslash escapes, from pos, stopping at any
// of the bytes in refuse.
func (in *inline) closer(pos int, c byte, refuse string) int {
	key := string(c) + refuse
	if at, ok := in.no[key]; ok && pos >= at {
		return -1
	}
	for i := pos; i < len(in.s); i++ {
		switch {
		case in.s[i] == '\\':
			i++
		case in.s[i] == c:
			return i
		case strings.IndexByte(refuse, in.s[i]) >= 0:
			return -1
		}
	}
	if refuse == "" {
		in.no[key] = pos
	}
	return -1
}

func (in *inline) destination() (string, bool) {
	if in.pos < len(in.s) && in.s[in.pos] == '<' {
		end := in.closer(in.pos+1, '>', "<\n")
		if end < 0 {
			return "", false
		}
		d := in.s[in.pos+1 : end]
		in.pos = end + 1
		return unescapeString(d), true
	}
	start, depth := in.pos, 0
loop:
	for in.pos < len(in.s) {
		c := in.s[in.pos]
		switch {
		case c == '\\' && in.pos+1 < len(in.s) && isPunctuation(in.s[in.pos+1]):
			in.pos++
		case c == '(':
			if depth++; depth > 32 {
				return "", false
			}
		case c == ')':
			if depth == 0 {
				break loop
			}
			depth--
		case c <= ' ' || c == 0x7f:
			break loop
		}
		in.pos++
	}
	if depth != 0 {
		return "", false
	}
	return unescapeString(in.s[start:in.pos]), true
}

func (in *inline) title() (string, bool) {
	if in.pos >= len(in.s) {
		return "", false
	}
	c := in.s[in.pos]
	refuse := ""
	switch c {
	case '"', '\'':
	case '(':
		c, refuse = ')', "("
	default:
		return "", false
	}
	end := in.closer(in.pos+1, c, refuse)
	if end < 0 {
		return "", false
	}
	t := in.s[in.pos+1 : end]
	in.pos = end + 1
	return unescapeString(t), true
}

// definitions takes the link reference definitions off the front of a
// paragraph (CommonMark 4.7).
func (p *parser) definitions(n *Node) {
	lines := n.b.lines
	if len(lines) == 0 || !strings.HasPrefix(strings.TrimLeft(lines[0], " \t"), "[") {
		return
	}
	in := &inline{s: strings.Join(lines, "\n"), no: map[string]int{}}
	used := 0
	for used < len(in.s) {
		in.pos = used
		for in.pos < len(in.s) && (in.s[in.pos] == ' ' || in.s[in.pos] == '\t') {
			in.pos++
		}
		label, k := labelAt(in.s[in.pos:])
		if k == 0 || strings.TrimSpace(label) == "" || !p.core && strings.HasPrefix(label, "^") {
			break
		}
		in.pos += k
		if in.pos >= len(in.s) || in.s[in.pos] != ':' {
			break
		}
		in.pos++
		in.skipSpaces()
		angle := in.pos < len(in.s) && in.s[in.pos] == '<'
		dest, ok := in.destination()
		if !ok || dest == "" && !angle {
			break
		}
		before := in.pos
		in.skipSpaces()
		title, hasTitle := "", false
		if in.pos > before {
			title, hasTitle = in.title()
		}
		atEnd := func() bool {
			for in.pos < len(in.s) && (in.s[in.pos] == ' ' || in.s[in.pos] == '\t') {
				in.pos++
			}
			return in.pos >= len(in.s) || in.s[in.pos] == '\n'
		}
		if !hasTitle || !atEnd() {
			// The definition may still end with its destination.
			title, in.pos = "", before
			if !atEnd() {
				break
			}
		}
		key := foldLabel(label)
		if _, ok := p.refs[key]; !ok {
			p.refs[key] = reference{dest, title}
		}
		used = in.pos + 1
	}
	if used == 0 {
		return
	}
	if used >= len(in.s) {
		n.b.lines = nil
		return
	}
	n.b.lines = strings.Split(in.s[used:], "\n")
}

// expand counts what a use of a reference copies, and refuses it beyond the
// size of the source: a long definition used over and over would otherwise
// grow without bound.
func (p *parser) expand(r reference) bool {
	if p.expanded += len(r.destination) + len(r.title); p.expanded <= p.expandable {
		return true
	}
	if !p.overused {
		p.overused = true
		p.file.defect("markdown.too-many-references", "references that would grow the text too far are read as text", 0)
	}
	return false
}

// inlines reads the text of every block below root.
func (p *parser) inlines(root *Node) {
	// The walk keeps its own place: nothing recurses on the depth of the tree.
	for n := root; n != nil; {
		next := n.first
		switch n.Kind {
		case Paragraph, Heading, TableCell:
			text := strings.Join(n.b.lines, "\n")
			if !p.core && n.Kind == Paragraph && n.parent.Kind == ListItem && n.parent.first == n {
				text = taskMarker(n.parent, text)
			}
			p.parseInline(n, strings.Trim(text, " \t\n"))
			next = nil
		}
		n.b = nil
		if next == nil {
			for next = n; next != nil && next.next == nil; next = next.parent {
			}
			if next != nil {
				next = next.next
			}
		}
		n = next
	}
}

// taskMarker takes "[ ]" or "[x]" off the first paragraph of an item (GFM
// 5.3).
func taskMarker(item *Node, text string) string {
	t := strings.TrimLeft(text, " \t")
	if len(t) < 4 || t[0] != '[' || t[2] != ']' || t[3] != ' ' && t[3] != '\t' && t[3] != '\n' || strings.TrimSpace(t[3:]) == "" {
		return text
	}
	switch t[1] {
	case ' ', '\t':
		item.Task = Unchecked
	case 'x', 'X':
		item.Task = Checked
	default:
		return text
	}
	return t[3:]
}

var (
	uriAutolink   = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9.+-]{1,31}:[^\x00-\x20<>]*>`)
	emailAutolink = regexp.MustCompile("^<[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*>")
	inlineTag     = regexp.MustCompile(`^(?:` + openTag + `|` + closeTag + `)`)
)

func (p *parser) parseInline(block *Node, s string) {
	in := &inline{s: s, p: p, node: block, no: map[string]int{}}
	for in.pos < len(in.s) {
		switch c := in.s[in.pos]; {
		case c == '\n':
			in.newline()
		case c == '\\':
			in.backslash()
		case c == '`':
			in.code()
		case c == '*' || c == '_' || c == '~' && !p.core:
			in.delimiterRun(c)
		case c == '[':
			in.pos++
			in.openBracket(in.text("["), false)
		case c == '!' && in.pos+1 < len(in.s) && in.s[in.pos+1] == '[':
			in.pos += 2
			in.openBracket(in.text("!["), true)
		case c == ']':
			in.closeBracket()
		case c == '<':
			in.angle()
		case c == '&':
			if v, n := entity(in.s[in.pos:]); n > 0 {
				in.text(v)
				in.pos += n
			} else {
				in.text("&")
				in.pos++
			}
		default:
			special := "\n\\`*_[]!<&"
			if !p.core {
				special += "~"
			}
			end := strings.IndexAny(in.s[in.pos+1:], special)
			if end < 0 {
				end = len(in.s)
			} else {
				end += in.pos + 1
			}
			t := in.s[in.pos:end]
			if end < len(in.s) && in.s[end] == '\n' {
				// The spaces before a line ending belong to the break.
				t = strings.TrimRight(t, " ")
			}
			if t != "" {
				in.text(t)
			}
			in.pos = end
		}
	}
	in.emphasis(nil)
	mergeText(block)
	if !p.core {
		autolinks(block)
	}
}

func (in *inline) add(n *Node) *Node {
	in.node.append(n)
	return n
}

func (in *inline) text(s string) *Node { return in.add(&Node{Kind: Text, Literal: s}) }

func (in *inline) newline() {
	start := in.pos
	for start > 0 && in.s[start-1] == ' ' {
		start--
	}
	kind := SoftBreak
	if in.pos-start >= 2 {
		kind = HardBreak
	}
	in.add(&Node{Kind: kind})
	in.pos++
	for in.pos < len(in.s) && (in.s[in.pos] == ' ' || in.s[in.pos] == '\t') {
		in.pos++
	}
}

func (in *inline) backslash() {
	in.pos++
	switch {
	case in.pos < len(in.s) && in.s[in.pos] == '\n':
		in.add(&Node{Kind: HardBreak})
		in.pos++
		for in.pos < len(in.s) && (in.s[in.pos] == ' ' || in.s[in.pos] == '\t') {
			in.pos++
		}
	case in.pos < len(in.s) && isPunctuation(in.s[in.pos]):
		in.text(in.s[in.pos : in.pos+1])
		in.pos++
	default:
		in.text("\\")
	}
}

func (in *inline) code() {
	start := in.pos
	for in.pos < len(in.s) && in.s[in.pos] == '`' {
		in.pos++
	}
	k := in.pos - start
	if in.ticks == nil {
		in.ticks = map[int][]int{}
		for i := 0; i < len(in.s); {
			if in.s[i] != '`' {
				i++
				continue
			}
			j := i
			for j < len(in.s) && in.s[j] == '`' {
				j++
			}
			in.ticks[j-i] = append(in.ticks[j-i], i)
			i = j
		}
	}
	list := in.ticks[k]
	i, _ := slices.BinarySearch(list, in.pos)
	if i >= len(list) {
		in.text(in.s[start:in.pos])
		return
	}
	body := strings.ReplaceAll(in.s[in.pos:list[i]], "\n", " ")
	if len(body) >= 2 && body[0] == ' ' && body[len(body)-1] == ' ' && strings.Trim(body, " ") != "" {
		body = body[1 : len(body)-1]
	}
	in.add(&Node{Kind: Code, Literal: body})
	in.pos = list[i] + k
}

// through reads raw HTML that ends with end.
func (in *inline) through(from int, end string) int {
	if at, ok := in.no[end]; ok && from >= at {
		return -1
	}
	i := strings.Index(in.s[from:], end)
	if i < 0 {
		in.no[end] = from
		return -1
	}
	return from + i + len(end)
}

func (in *inline) angle() {
	s := in.s[in.pos:]
	if m := uriAutolink.FindString(s); m != "" {
		in.autolink(m[1:len(m)-1], m[1:len(m)-1])
		in.pos += len(m)
		return
	}
	if m := emailAutolink.FindString(s); m != "" {
		in.autolink("mailto:"+m[1:len(m)-1], m[1:len(m)-1])
		in.pos += len(m)
		return
	}
	end := -1
	switch {
	case strings.HasPrefix(s, "<!-->"):
		end = in.pos + 5
	case strings.HasPrefix(s, "<!--->"):
		end = in.pos + 6
	case strings.HasPrefix(s, "<!--"):
		end = in.through(in.pos+4, "-->")
	case strings.HasPrefix(s, "<![CDATA["):
		end = in.through(in.pos+9, "]]>")
	case strings.HasPrefix(s, "<?"):
		end = in.through(in.pos+2, "?>")
	case len(s) > 2 && s[1] == '!' && (s[2]|0x20) >= 'a' && (s[2]|0x20) <= 'z':
		end = in.through(in.pos+2, ">")
	default:
		if m := inlineTag.FindString(s); m != "" {
			end = in.pos + len(m)
		}
	}
	if end < 0 {
		in.text("<")
		in.pos++
		return
	}
	in.add(&Node{Kind: RawHTML, Literal: in.s[in.pos:end]})
	in.pos = end
}

func (in *inline) autolink(destination, text string) {
	l := in.add(&Node{Kind: Link, Destination: destination, Autolink: true})
	l.append(&Node{Kind: Text, Literal: text})
}

func (in *inline) delimiterRun(c byte) {
	start := in.pos
	for in.pos < len(in.s) && in.s[in.pos] == c {
		in.pos++
	}
	before, after := '\n', '\n'
	if start > 0 {
		before, _ = utf8.DecodeLastRuneInString(in.s[:start])
	}
	if in.pos < len(in.s) {
		after, _ = utf8.DecodeRuneInString(in.s[in.pos:])
	}
	space := func(r rune) bool {
		return r == '\t' || r == '\n' || r == '\f' || r == '\r' || unicode.Is(unicode.Zs, r)
	}
	punct := func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSymbol(r) }
	left := !space(after) && (!punct(after) || space(before) || punct(before))
	right := !space(before) && (!punct(before) || space(after) || punct(after))
	open, shut := left, right
	if c == '_' {
		open = left && (!right || punct(before))
		shut = right && (!left || punct(after))
	}
	n := in.text(in.s[start:in.pos])
	count := in.pos - start
	// Strikethrough takes one or two tildes (GFM 6.5).
	if c == '~' && count > 2 {
		return
	}
	if !open && !shut {
		return
	}
	in.runs++
	d := &delimiter{seq: in.runs, node: n, c: c, count: count, original: count, canOpen: open, canClose: shut, prev: in.delims}
	if in.delims != nil {
		in.delims.next = d
	}
	in.delims = d
}

func (in *inline) remove(d *delimiter) {
	if d.prev != nil {
		d.prev.next = d.next
	}
	if d.next != nil {
		d.next.prev = d.prev
	} else {
		in.delims = d.prev
	}
}

// wrap moves the nodes after open up to but not including end into outer,
// which takes their place. It refuses beyond the depth limit.
func (in *inline) wrap(outer, open, end *Node) bool {
	height := 0
	for c := open.next; c != end; c = c.next {
		height = max(height, c.depth)
	}
	if height >= in.p.maxDepth {
		return false
	}
	outer.depth = height + 1
	for c := open.next; c != end; {
		next := c.next
		c.unlink()
		outer.append(c)
		c = next
	}
	open.insertAfter(outer)
	return true
}

// emphasis pairs the delimiters above bottom.
func (in *inline) emphasis(bottom *delimiter) {
	type key struct {
		c       byte
		canOpen bool
		mod     int
	}
	// openersBottom is, for each kind, the run up to which the last failed
	// search found no opener.
	openersBottom := map[key]int{}
	var closer *delimiter
	for d := in.delims; d != nil && d != bottom; d = d.prev {
		closer = d
	}
	for closer != nil {
		if !closer.canClose {
			closer = closer.next
			continue
		}
		k := key{closer.c, closer.canOpen, closer.original % 3}
		stop := openersBottom[k]
		var opener *delimiter
		for d := closer.prev; d != nil && d != bottom && d.seq > stop; d = d.prev {
			if d.c != closer.c || !d.canOpen {
				continue
			}
			if closer.c == '~' {
				if d.count != closer.count {
					continue
				}
			} else if (closer.canOpen || d.canClose) && closer.original%3 != 0 && (d.original+closer.original)%3 == 0 {
				continue
			}
			opener = d
			break
		}
		if opener == nil {
			if closer.prev != nil {
				openersBottom[k] = closer.prev.seq
			}
			next := closer.next
			if !closer.canOpen {
				in.remove(closer)
			}
			closer = next
			continue
		}
		use, kind := 1, Emphasis
		switch {
		case closer.c == '~':
			use, kind = closer.count, Strikethrough
		case closer.count >= 2 && opener.count >= 2:
			use, kind = 2, Strong
		}
		if !in.wrap(&Node{Kind: kind}, opener.node, closer.node) {
			// Too deep. Every earlier opener would hold as much, so none of
			// them is tried again, each over a longer stretch.
			for closer.prev != nil && closer.prev != bottom {
				in.remove(closer.prev)
			}
			next := closer.next
			in.remove(closer)
			closer = next
			continue
		}
		opener.count -= use
		closer.count -= use
		opener.node.Literal = opener.node.Literal[:opener.count]
		closer.node.Literal = closer.node.Literal[:closer.count]
		opener.next, closer.prev = closer, opener
		if opener.count == 0 {
			opener.node.unlink()
			in.remove(opener)
		}
		if closer.count == 0 {
			next := closer.next
			closer.node.unlink()
			in.remove(closer)
			closer = next
		}
	}
	in.delims = bottom
	if bottom != nil {
		bottom.next = nil
	}
}

func (in *inline) openBracket(n *Node, image bool) {
	if in.brackets != nil {
		in.brackets.bracketAfter = true
	}
	in.brackets = &bracket{node: n, image: image, pos: in.pos, delims: in.delims, prev: in.brackets}
}

func (in *inline) closeBracket() {
	in.pos++
	start := in.pos
	opener := in.brackets
	if opener == nil {
		in.text("]")
		return
	}
	if !opener.image && opener.pos < in.linkAt {
		in.brackets = opener.prev
		in.text("]")
		return
	}
	var dest, title string
	found := false
	if in.pos < len(in.s) && in.s[in.pos] == '(' {
		in.pos++
		in.skipSpaces()
		var ok bool
		if dest, ok = in.destination(); ok {
			before := in.pos
			in.skipSpaces()
			if in.pos > before {
				title, _ = in.title()
				in.skipSpaces()
			}
			if in.pos < len(in.s) && in.s[in.pos] == ')' {
				in.pos++
				found = true
			}
		}
		if !found {
			in.pos, dest, title = start, "", ""
		}
	}
	if !found {
		label, k := labelAt(in.s[in.pos:])
		if (k == 0 || label == "") && !opener.bracketAfter && start-1-opener.pos <= 999 {
			// A collapsed or shortcut reference is labelled by its text.
			label = in.s[opener.pos : start-1]
		}
		if label != "" {
			if r, ok := in.p.refs[foldLabel(label)]; ok && in.p.expand(r) {
				dest, title, found = r.destination, r.title, true
				in.pos += k
			}
		}
	}
	if !found && !in.p.core && !opener.image && opener.pos < start-1 && in.s[opener.pos] == '^' && !opener.bracketAfter &&
		start-1-opener.pos <= 999 {
		label := in.s[opener.pos+1 : start-1]
		if in.p.notes[foldLabel(label)] {
			for opener.node.next != nil {
				opener.node.next.unlink()
			}
			opener.node.Kind, opener.node.Literal, opener.node.Label = FootnoteReference, "", label
			in.brackets = opener.prev
			for in.delims != opener.delims {
				in.remove(in.delims)
			}
			return
		}
	}
	if !found {
		in.brackets = opener.prev
		in.pos = start
		in.text("]")
		return
	}
	kind := Link
	if opener.image {
		kind = Image
	}
	link := &Node{Kind: kind, Destination: dest, Title: title}
	in.emphasis(opener.delims)
	if !in.wrap(link, opener.node, nil) {
		// Too deep, and so is whatever an earlier bracket would hold.
		in.brackets = nil
		in.text("]")
		return
	}
	opener.node.unlink()
	in.brackets = opener.prev
	if !opener.image {
		in.linkAt = opener.pos
	}
}

// mergeText joins neighbouring text nodes.
func mergeText(root *Node) {
	stack := []*Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for c := n.first; c != nil; c = c.next {
			if c.Kind == Text {
				var b strings.Builder
				for c.next != nil && c.next.Kind == Text {
					if b.Len() == 0 {
						b.WriteString(c.Literal)
					}
					b.WriteString(c.next.Literal)
					c.next.unlink()
				}
				if b.Len() > 0 {
					c.Literal = b.String()
				}
			} else if c.first != nil {
				stack = append(stack, c)
			}
		}
	}
}

// Extended autolinks (GFM 6.9).

func autolinks(root *Node) {
	stack := []*Node{root}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for c := n.first; c != nil; {
			next := c.next
			switch {
			case c.Kind == Text:
				linkText(c)
			case c.Kind != Link && c.first != nil:
				stack = append(stack, c)
			}
			c = next
		}
	}
}

func alphanumeric(c byte) bool {
	return c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// domain reads a valid domain at the start of s: segments of letters, digits,
// "-" and "_" with a period, and no "_" in the last two.
func domain(s string) int {
	n := 0
	for n < len(s) && n < 254 {
		r, k := utf8.DecodeRuneInString(s[n:])
		if r != '-' && r != '_' && r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		n += k
	}
	parts := strings.Split(strings.TrimRight(s[:n], "."), ".")
	if len(parts) < 2 {
		return 0
	}
	for _, p := range parts[len(parts)-2:] {
		if strings.Contains(p, "_") {
			return 0
		}
	}
	return n
}

// trimLink drops the punctuation that ends a sentence, not an address.
func trimLink(s string) string {
	open, shut := strings.Count(s, "("), strings.Count(s, ")")
	for s != "" {
		switch c := s[len(s)-1]; {
		case strings.IndexByte("?!.,:*_~'\"", c) >= 0:
			s = s[:len(s)-1]
		case c == ')' && shut > open:
			s, shut = s[:len(s)-1], shut-1
		case c == ';':
			i := len(s) - 2
			for i > 0 && i > len(s)-34 && alphanumeric(s[i]) {
				i--
			}
			if i >= 0 && s[i] == '&' && i < len(s)-2 {
				s = s[:i]
			} else {
				s = s[:len(s)-1]
			}
		default:
			return s
		}
	}
	return s
}

func linkText(node *Node) {
	s := node.Literal
	if !strings.Contains(s, "www.") && !strings.Contains(s, "://") && !strings.Contains(s, "@") {
		return
	}
	type found struct {
		start, end int
		dest       string
	}
	var list []found
	last := 0 // the end of the link before
	for i := 0; i < len(s); i++ {
		var f found
		switch c := s[i]; {
		case c == 'w' || c == 'h' || c == 'f':
			if i > 0 && strings.IndexByte(" \t\n*_~(", s[i-1]) < 0 {
				continue
			}
			rest := s[i:]
			scheme := ""
			for _, p := range []string{"http://", "https://", "ftp://"} {
				if strings.HasPrefix(rest, p) {
					scheme = p
				}
			}
			if scheme == "" && !strings.HasPrefix(rest, "www.") {
				continue
			}
			if domain(rest[len(scheme):]) == 0 {
				continue
			}
			end := strings.IndexAny(rest, " \t\n<")
			if end < 0 {
				end = len(rest)
			}
			text := trimLink(rest[:end])
			f = found{i, i + len(text), text}
			if scheme == "" {
				f.dest = "http://" + text
			}
		case c == '@':
			start := i
			for start > last && (alphanumeric(s[start-1]) || strings.IndexByte(".+-_", s[start-1]) >= 0) {
				start--
			}
			end := i + 1
			for end < len(s) && (alphanumeric(s[end]) || strings.IndexByte("-_", s[end]) >= 0 ||
				s[end] == '.' && end+1 < len(s) && alphanumeric(s[end+1])) {
				end++
			}
			if start == i || !strings.Contains(s[i+1:end], ".") || s[end-1] == '-' || s[end-1] == '_' {
				continue
			}
			f = found{start, end, "mailto:" + s[start:end]}
			for _, p := range []string{"mailto:", "xmpp:"} {
				if strings.HasSuffix(s[last:start], p) {
					if p == "xmpp:" && end < len(s) && s[end] == '/' {
						// One resource may follow an XMPP address.
						k := end + 1
						for k < len(s) && (alphanumeric(s[k]) || s[k] == '@' || s[k] == '.') {
							k++
						}
						if k = end + len(strings.TrimRight(s[end:k], ".")); k > end+1 {
							f.end, end = k, k
						}
					}
					f.start, f.dest = start-len(p), s[start-len(p):end]
				}
			}
		default:
			continue
		}
		if f.end <= f.start || f.start < last {
			continue
		}
		list = append(list, f)
		last = f.end
		i = f.end - 1
	}
	if list == nil {
		return
	}
	at, pos := node, 0
	for _, f := range list {
		link := &Node{Kind: Link, Destination: f.dest, Autolink: true}
		link.append(&Node{Kind: Text, Literal: s[f.start:f.end]})
		if pos == 0 {
			node.Literal = s[:f.start]
		} else {
			between := &Node{Kind: Text, Literal: s[pos:f.start]}
			at.insertAfter(between)
			at = between
		}
		at.insertAfter(link)
		at, pos = link, f.end
	}
	if pos < len(s) {
		at.insertAfter(&Node{Kind: Text, Literal: s[pos:]})
	}
	if node.Literal == "" {
		node.unlink()
	}
}
