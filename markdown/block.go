package markdown

import (
	"regexp"
	"strconv"
	"strings"
)

// The block structure is read as CommonMark's appendix describes: each line
// meets the open containers, then the block starts, then lazy continuation.

type blockState struct {
	open      bool
	lines     []string
	lastBlank bool
	// list markers and item indents
	marker        byte // '-', '+', '*', '.' or ')'
	padding       int  // columns a line needs to continue an item
	markerOffset  int
	fenceChar     byte // of a fenced code block, 0 for an indented one
	fenceLen      int
	fenceIndent   int
	htmlCondition int
}

type parser struct {
	core     bool
	maxDepth int
	file     *File
	refs     map[string]reference
	notes    map[string]bool

	line         string
	offset       int // bytes of the line consumed
	column       int
	partialTab   bool
	nextNonspace int
	nextColumn   int
	indent       int
	blank        bool
	tip          *Node
	depth        int // containers open
	read         int // bytes of the source before the line
	deep         bool
	spent        bool // the line opened a block and holds no text of it
	cells        int

	expanded, expandable int // bytes copied from reference definitions
	overused             bool
}

func newBlock(k Kind) *Node { return &Node{Kind: k, b: &blockState{open: true}} }

func (p *parser) blocks(text string) *Node {
	root := newBlock(Document)
	p.tip = root
	for text != "" {
		line, rest := cutLine(text)
		p.addLine(line)
		p.read += len(text) - len(rest)
		text = rest
	}
	for p.tip != nil {
		p.finalize(p.tip)
	}
	return root
}

func (p *parser) findNonspace() {
	i, col := p.offset, p.column
	for i < len(p.line) {
		if c := p.line[i]; c == ' ' {
			col++
		} else if c == '\t' {
			col += 4 - col%4
		} else {
			break
		}
		i++
	}
	p.nextNonspace, p.nextColumn = i, col
	p.indent = col - p.column
	p.blank = i >= len(p.line)
}

// advance consumes count bytes, or count columns, of which a tab may give
// only some.
func (p *parser) advance(count int, columns bool) {
	for count > 0 && p.offset < len(p.line) {
		if p.line[p.offset] == '\t' {
			toTab := 4 - p.column%4
			if columns {
				p.partialTab = toTab > count
				n := min(toTab, count)
				p.column += n
				if !p.partialTab {
					p.offset++
				}
				count -= n
			} else {
				p.partialTab = false
				p.column += toTab
				p.offset++
				count--
			}
		} else {
			p.partialTab = false
			p.offset++
			p.column++
			count--
		}
	}
}

func (p *parser) advanceNonspace() {
	p.offset, p.column, p.partialTab = p.nextNonspace, p.nextColumn, false
}

func (p *parser) peek(i int) byte {
	if i < len(p.line) {
		return p.line[i]
	}
	return 0
}

// rest is what is left of the line, a partly consumed tab as spaces.
func (p *parser) rest() string {
	if p.partialTab {
		return strings.Repeat(" ", 4-p.column%4) + p.line[p.offset+1:]
	}
	return p.line[p.offset:]
}

const (
	noMatch = iota
	matched
	lineDone
)

func (p *parser) continues(n *Node) int {
	b := n.b
	switch n.Kind {
	case Document, List:
		return matched
	case BlockQuote:
		if p.indent >= 4 || p.peek(p.nextNonspace) != '>' {
			return noMatch
		}
		p.advanceNonspace()
		p.advance(1, false)
		if c := p.peek(p.offset); c == ' ' || c == '\t' {
			p.advance(1, true)
		}
	case ListItem:
		switch {
		case p.blank:
			if n.first == nil {
				return noMatch
			}
			p.advanceNonspace()
		case p.indent >= b.markerOffset+b.padding:
			p.advance(b.markerOffset+b.padding, true)
		default:
			return noMatch
		}
	case FootnoteDefinition:
		switch {
		case p.blank:
			p.advanceNonspace()
		case p.indent >= 4:
			p.advance(4, true)
		default:
			return noMatch
		}
	case CodeBlock:
		if b.fenceChar != 0 {
			if p.indent <= 3 && p.peek(p.nextNonspace) == b.fenceChar {
				s := p.line[p.nextNonspace:]
				k := 0
				for k < len(s) && s[k] == b.fenceChar {
					k++
				}
				if k >= b.fenceLen && strings.TrimRight(s[k:], " \t") == "" {
					p.finalize(n)
					return lineDone
				}
			}
			for i := b.fenceIndent; i > 0; i-- {
				if c := p.peek(p.offset); c != ' ' && c != '\t' {
					break
				}
				p.advance(1, true)
			}
		} else {
			switch {
			case p.indent >= 4:
				p.advance(4, true)
			case p.blank:
				p.advanceNonspace()
			default:
				return noMatch
			}
		}
	case HTMLBlock:
		if p.blank && b.htmlCondition >= 6 {
			return noMatch
		}
	case Paragraph, Table:
		if p.blank {
			return noMatch
		}
	default:
		return noMatch
	}
	return matched
}

func accepts(k Kind) bool {
	return k == Paragraph || k == CodeBlock || k == HTMLBlock || k == Table
}

func canContain(parent, child Kind) bool {
	switch parent {
	case List:
		return child == ListItem
	case Document, BlockQuote, ListItem, FootnoteDefinition:
		return child != ListItem
	}
	return false
}

func (p *parser) addChild(k Kind) *Node {
	for !canContain(p.tip.Kind, k) {
		p.finalize(p.tip)
	}
	n := newBlock(k)
	p.tip.append(n)
	p.tip = n
	p.depth++
	return n
}

func (p *parser) finalize(n *Node) {
	b := n.b
	b.open = false
	p.tip = n.parent
	p.depth--
	switch n.Kind {
	case Paragraph:
		p.definitions(n)
		if len(b.lines) == 0 {
			n.unlink()
		}
	case CodeBlock:
		if b.fenceChar == 0 {
			i := len(b.lines)
			for i > 0 && strings.TrimLeft(b.lines[i-1], " \t") == "" {
				i--
			}
			b.lines = b.lines[:i]
		}
		n.Literal = joinLines(b.lines)
	case HTMLBlock:
		n.Literal = strings.TrimRight(joinLines(b.lines), "\n")
	case List:
		n.Tight = true
		for item := n.first; item != nil && n.Tight; item = item.next {
			if endsBlank(item) && item.next != nil {
				n.Tight = false
				break
			}
			for sub := item.first; sub != nil; sub = sub.next {
				if (item.next != nil || sub.next != nil) && endsBlank(sub) {
					n.Tight = false
					break
				}
			}
		}
	}
}

func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// endsBlank reports whether a blank line follows the content of n.
func endsBlank(n *Node) bool {
	for range maxNesting * 2 {
		if n == nil {
			return false
		}
		if n.b.lastBlank {
			return true
		}
		if n.Kind != List && n.Kind != ListItem {
			return false
		}
		n = n.last
	}
	return false
}

var (
	atxStart    = regexp.MustCompile(`^#{1,6}(?:[ \t]+|$)`)
	fenceStart  = regexp.MustCompile("^(?:`{3,}[^`]*$|~{3,})")
	setextLine  = regexp.MustCompile(`^(?:=+|-+)[ \t]*$`)
	orderedMark = regexp.MustCompile(`^(\d{1,9})([.)])`)
	tagNames    = `[A-Za-z][A-Za-z0-9-]*`
	attrPattern = `(?:[ \t\n]+[a-zA-Z_:][a-zA-Z0-9_.:-]*(?:[ \t\n]*=[ \t\n]*(?:[^"'=<>` + "`" + `\x00-\x20]+|'[^']*'|"[^"]*"))?)`
	openTag     = `<` + tagNames + attrPattern + `*[ \t\n]*/?>`
	closeTag    = `</` + tagNames + `[ \t\n]*>`
	htmlStarts  = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^<(?:script|pre|textarea|style)(?:[ \t>]|$)`),
		regexp.MustCompile(`^<!--`),
		regexp.MustCompile(`^<\?`),
		regexp.MustCompile(`^<![A-Za-z]`),
		regexp.MustCompile(`^<!\[CDATA\[`),
		regexp.MustCompile(`(?i)^</?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)(?:[ \t]|/?>|$)`),
		regexp.MustCompile(`^(?:` + openTag + `|` + closeTag + `)[ \t]*$`),
	}
	htmlEnds = []*regexp.Regexp{
		regexp.MustCompile(`(?i)</(?:script|pre|textarea|style)>`),
		regexp.MustCompile(`-->`),
		regexp.MustCompile(`\?>`),
		regexp.MustCompile(`>`),
		regexp.MustCompile(`\]\]>`),
	}
)

func thematicBreak(s string) bool {
	if s == "" {
		return false
	}
	c := s[0]
	if c != '*' && c != '-' && c != '_' {
		return false
	}
	n := 0
	for i := range len(s) {
		switch s[i] {
		case c:
			n++
		case ' ', '\t':
		default:
			return false
		}
	}
	return n >= 3
}

// room reports whether another container may open.
func (p *parser) room() bool {
	if p.depth < p.maxDepth {
		return true
	}
	if !p.deep {
		p.deep = true
		p.file.defect("markdown.too-deep", "blocks nested too deeply are read as text", p.read)
	}
	return false
}

const (
	noStart = iota
	containerStart
	leafStart
)

// start tries to open a block at the line's position. allClosed reports that
// the line met every open block.
func (p *parser) start(container *Node, closeUnmatched func()) (int, *Node) {
	indented := p.indent >= 4
	c := p.peek(p.nextNonspace)
	s := ""
	if !indented && p.nextNonspace < len(p.line) {
		s = p.line[p.nextNonspace:]
	}
	if !indented && c == '>' && p.room() {
		p.advanceNonspace()
		p.advance(1, false)
		if c := p.peek(p.offset); c == ' ' || c == '\t' {
			p.advance(1, true)
		}
		closeUnmatched()
		return containerStart, p.addChild(BlockQuote)
	}
	if c == '#' {
		if m := atxStart.FindString(s); m != "" {
			p.advanceNonspace()
			p.advance(len(m), false)
			closeUnmatched()
			n := p.addChild(Heading)
			n.Level = strings.Count(m, "#")
			text := strings.TrimRight(p.line[p.offset:], " \t")
			if t := strings.TrimRight(text, "#"); t == "" || t[len(t)-1] == ' ' || t[len(t)-1] == '\t' {
				text = strings.TrimRight(t, " \t")
			}
			n.b.lines = []string{text}
			p.advance(len(p.line), false)
			return leafStart, n
		}
	}
	if c == '`' || c == '~' {
		if fenceStart.MatchString(s) {
			k := 0
			for k < len(s) && s[k] == c {
				k++
			}
			closeUnmatched()
			n := p.addChild(CodeBlock)
			n.b.fenceChar, n.b.fenceLen, n.b.fenceIndent = c, k, p.indent
			n.Info = unescapeString(strings.Trim(s[k:], " \t"))
			p.advance(len(p.line), false)
			p.spent = true
			return leafStart, n
		}
	}
	if c == '<' && s != "" {
		for i, re := range htmlStarts {
			if re.MatchString(s) && (i < 6 || container.Kind != Paragraph && !(p.tip.Kind == Paragraph && !p.blank)) {
				closeUnmatched()
				n := p.addChild(HTMLBlock)
				n.b.htmlCondition = i + 1
				return leafStart, n
			}
		}
	}
	if !indented && container.Kind == Paragraph && setextLine.MatchString(s) {
		closeUnmatched()
		p.definitions(container)
		if len(container.b.lines) > 0 {
			container.Kind = Heading
			container.Level = 1
			if c == '-' {
				container.Level = 2
			}
			p.advance(len(p.line), false)
			return leafStart, container
		}
	}
	if !indented && !p.core && (c == '|' || c == '-' || c == ':') && container.Kind == Paragraph {
		if n := p.tableStart(container, s, closeUnmatched); n != nil {
			return leafStart, n
		}
	}
	if !indented && thematicBreak(s) {
		closeUnmatched()
		n := p.addChild(ThematicBreak)
		p.advance(len(p.line), false)
		return leafStart, n
	}
	if !indented && !p.core && c == '[' && p.peek(p.nextNonspace+1) == '^' && p.room() {
		if label, n := footnoteLabel(s); n > 0 && n < len(s) && s[n] == ':' && container.Kind != Paragraph {
			p.advanceNonspace()
			p.advance(n+1, false)
			for c := p.peek(p.offset); c == ' ' || c == '\t'; c = p.peek(p.offset) {
				p.advance(1, true)
			}
			closeUnmatched()
			def := p.addChild(FootnoteDefinition)
			def.Label = label
			p.notes[foldLabel(label)] = true
			return containerStart, def
		}
	}
	if (!indented || container.Kind == List) && p.indent < 4 && p.room() {
		if n := p.listStart(container, s, closeUnmatched); n != nil {
			return containerStart, n
		}
	}
	if indented && p.tip.Kind != Paragraph && !p.blank {
		p.advance(4, true)
		closeUnmatched()
		return leafStart, p.addChild(CodeBlock)
	}
	return noStart, container
}

func (p *parser) listStart(container *Node, s string, closeUnmatched func()) *Node {
	if s == "" {
		return nil
	}
	var (
		ordered bool
		number  int
		delim   byte
		width   int
	)
	switch s[0] {
	case '-', '+', '*':
		delim, width = s[0], 1
	default:
		m := orderedMark.FindStringSubmatch(s)
		if m == nil {
			return nil
		}
		ordered = true
		number, _ = strconv.Atoi(m[1])
		delim, width = m[2][0], len(m[0])
		if container.Kind == Paragraph && number != 1 {
			return nil
		}
	}
	if width < len(s) && s[width] != ' ' && s[width] != '\t' {
		return nil
	}
	// An item that interrupts a paragraph is not empty.
	if container.Kind == Paragraph && strings.TrimLeft(s[width:], " \t") == "" {
		return nil
	}
	markerOffset := p.indent
	p.advanceNonspace()
	p.advance(width, true)
	spacesStart, spacesColumn, partial := p.offset, p.column, p.partialTab
	for {
		p.advance(1, true)
		c := p.peek(p.offset)
		if p.column-spacesColumn >= 5 || c != ' ' && c != '\t' {
			break
		}
	}
	blank := p.offset >= len(p.line)
	spaces := p.column - spacesColumn
	padding := width + spaces
	if spaces >= 5 || spaces < 1 || blank {
		padding = width + 1
		p.offset, p.column, p.partialTab = spacesStart, spacesColumn, partial
		if c := p.peek(p.offset); c == ' ' || c == '\t' {
			p.advance(1, true)
		}
	}
	closeUnmatched()
	if p.tip.Kind != List || p.tip.b.marker != delim || p.tip.Ordered != ordered {
		list := p.addChild(List)
		list.Ordered, list.Start, list.b.marker = ordered, number, delim
	}
	item := p.addChild(ListItem)
	item.b.marker, item.b.padding, item.b.markerOffset = delim, padding, markerOffset
	return item
}

func (p *parser) addLine(line string) {
	p.line, p.offset, p.column, p.partialTab, p.spent = line, 0, 0, false, false
	container := p.tip
	// The blocks still open are the last children, from the root down.
	root := p.tip
	for root.parent != nil {
		root = root.parent
	}
	container = root
	for container.last != nil && container.last.b.open {
		next := container.last
		p.findNonspace()
		switch p.continues(next) {
		case lineDone:
			return
		case noMatch:
			goto matchedAll
		}
		container = next
	}
matchedAll:
	last := container
	allClosed := container == p.tip
	oldTip := p.tip
	closeUnmatched := func() {
		for !allClosed && oldTip != last {
			parent := oldTip.parent
			p.finalize(oldTip)
			oldTip = parent
		}
		allClosed = true
	}
	matchedLeaf := container.Kind == CodeBlock || container.Kind == HTMLBlock
	for !matchedLeaf {
		p.findNonspace()
		kind, n := p.start(container, closeUnmatched)
		if kind == noStart {
			break
		}
		container = n
		if kind == leafStart {
			matchedLeaf = true
		}
	}
	if !matchedLeaf {
		p.advanceNonspace()
	}
	if !allClosed && !p.blank && p.tip.Kind == Paragraph && !matchedLeaf {
		// A lazy continuation line.
		p.tip.b.lines = append(p.tip.b.lines, p.line[p.offset:])
		return
	}
	closeUnmatched()
	if p.blank && container.last != nil {
		container.last.b.lastBlank = true
	}
	t := container.Kind
	blankCounts := p.blank && !(t == BlockQuote || t == FootnoteDefinition ||
		t == CodeBlock && container.b.fenceChar != 0 ||
		t == ListItem && container.first == nil)
	for c := container; c != nil; c = c.parent {
		c.b.lastBlank = false
	}
	container.b.lastBlank = blankCounts
	switch {
	case p.spent:
	case t == Table:
		if !p.blank {
			p.tableRow(container, p.line[p.nextNonspace:])
		}
	case accepts(t):
		container.b.lines = append(container.b.lines, p.rest())
		if t == HTMLBlock {
			if i := container.b.htmlCondition; i <= 5 && htmlEnds[i-1].MatchString(p.line[min(p.offset, len(p.line)):]) {
				p.finalize(container)
			}
		}
	case p.offset < len(p.line) && !p.blank:
		n := p.addChild(Paragraph)
		n.b.lines = []string{p.line[p.offset:]}
	}
}

// Tables (GFM 4.10).

const maxColumns, maxTableCells = 1000, 200_000

// cellsOf splits a row at the pipes that no backslash escapes.
func cellsOf(s string) []string {
	s = strings.Trim(s, " \t")
	s = strings.TrimPrefix(s, "|")
	if strings.HasSuffix(s, "|") && !strings.HasSuffix(s, `\|`) {
		s = s[:len(s)-1]
	}
	var cells []string
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '|':
			b.WriteByte('|')
			i++
		case s[i] == '|':
			cells = append(cells, strings.Trim(b.String(), " \t"))
			b.Reset()
		default:
			b.WriteByte(s[i])
		}
	}
	return append(cells, strings.Trim(b.String(), " \t"))
}

var delimiterCell = regexp.MustCompile(`^:?-+:?$`)

// tableStart opens a table when s is a delimiter row that fits the last line
// of the paragraph.
func (p *parser) tableStart(para *Node, s string, closeUnmatched func()) *Node {
	lines := para.b.lines
	if len(lines) == 0 || !strings.ContainsAny(s, "|-") {
		return nil
	}
	cols := cellsOf(s)
	if len(cols) > maxColumns {
		return nil
	}
	align := make([]Alignment, len(cols))
	for i, c := range cols {
		if !delimiterCell.MatchString(c) {
			return nil
		}
		switch l, r := c[0] == ':', c[len(c)-1] == ':'; {
		case l && r:
			align[i] = AlignCenter
		case l:
			align[i] = AlignLeft
		case r:
			align[i] = AlignRight
		}
	}
	header := lines[len(lines)-1]
	// A single column needs a pipe, or the line would underline a heading.
	if len(cellsOf(header)) != len(cols) || len(cols) == 1 && !strings.Contains(s, "|") {
		return nil
	}
	closeUnmatched()
	para.b.lines = lines[:len(lines)-1]
	p.finalize(para)
	t := p.addChild(Table)
	t.Align = align
	p.tableRow(t, header)
	t.first.Header = true
	p.advance(len(p.line), false)
	p.spent = true
	return t
}

func (p *parser) tableRow(t *Node, line string) {
	// Rows are filled to the width of the table, which a short line must not
	// turn into unbounded work.
	if p.cells += len(t.Align); p.cells > maxTableCells {
		return
	}
	cells := cellsOf(line)
	row := newBlock(TableRow)
	row.b.open = false
	for i := range t.Align {
		c := newBlock(TableCell)
		c.b.open = false
		if i < len(cells) {
			c.b.lines = []string{cells[i]}
		}
		row.append(c)
	}
	t.append(row)
}
