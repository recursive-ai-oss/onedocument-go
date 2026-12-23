// Package markdown parses CommonMark 0.31.2 with the GitHub Flavored Markdown
// extensions (tables, strikethrough, task list items, extended autolinks),
// footnotes and front matter. Packages markdown/mddoc, markdown/mdsheet and
// markdown/mdslides read Markdown into a word-processing document and write
// documents, workbooks and presentations as Markdown.
//
// Parsing gives a tree; the subpackages convert.
//
//	file, err := markdown.Parse([]byte("# Title"))
//	if err != nil {
//		return err
//	}
//	fmt.Println(file != nil)
package markdown

import (
	"bytes"
	"iter"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

// Kind says what a Node is.
type Kind uint8

// The node kinds. The kinds up to TableCell are blocks, the rest inlines.
const (
	Document Kind = iota + 1
	BlockQuote
	List
	ListItem
	CodeBlock
	HTMLBlock
	Paragraph
	Heading
	ThematicBreak
	FootnoteDefinition
	Table
	TableRow
	TableCell

	Text
	SoftBreak
	HardBreak
	Code
	Emphasis
	Strong
	Strikethrough
	Link
	Image
	RawHTML
	FootnoteReference
)

// Alignment is the alignment of a table column.
type Alignment uint8

// The alignments of a column.
const (
	AlignNone Alignment = iota
	AlignLeft
	AlignCenter
	AlignRight
)

// Task says whether a list item is a task.
type Task uint8

// The task states.
const (
	NotTask Task = iota
	Unchecked
	Checked
)

// Node is a node of the tree. Which fields are set depends on Kind.
type Node struct {
	Kind Kind
	// Literal is the text of Text, Code, CodeBlock, HTMLBlock and RawHTML.
	Literal string
	// Info is the info string of a fenced code block.
	Info string
	// Destination and Title are those of Link and Image, with escapes and
	// character references resolved.
	Destination, Title string
	// Autolink marks a link written as its own address.
	Autolink bool
	// Label is that of a footnote definition or reference.
	Label string
	// Level is 1 to 6 for a Heading.
	Level int
	// Ordered, Start and Tight describe a List.
	Ordered bool
	Start   int
	Tight   bool
	// Task is set on a ListItem that begins with a task marker, which is not
	// part of its content.
	Task Task
	// Align has an entry for each column of a Table. Header marks its first
	// row.
	Align  []Alignment
	Header bool

	parent, first, last, prev, next *Node
	depth                           int // the height of an inline tree
	b                               *blockState
}

// Parent returns the node that holds n, or nil for the root.
func (n *Node) Parent() *Node { return n.parent }

// FirstChild returns the first node n holds, or nil.
func (n *Node) FirstChild() *Node { return n.first }

// Next returns the node after n in its parent, or nil.
func (n *Node) Next() *Node { return n.next }

// Children iterates over the nodes n holds.
func (n *Node) Children() iter.Seq[*Node] {
	return func(yield func(*Node) bool) {
		for c := n.first; c != nil; c = c.next {
			if !yield(c) {
				return
			}
		}
	}
}

func (n *Node) append(c *Node) {
	c.parent, c.prev, c.next = n, n.last, nil
	if n.last != nil {
		n.last.next = c
	} else {
		n.first = c
	}
	n.last = c
}

func (n *Node) unlink() {
	p := n.parent
	if p == nil {
		return
	}
	if n.prev != nil {
		n.prev.next = n.next
	} else {
		p.first = n.next
	}
	if n.next != nil {
		n.next.prev = n.prev
	} else {
		p.last = n.prev
	}
	n.parent, n.prev, n.next = nil, nil, nil
}

func (n *Node) insertAfter(c *Node) {
	c.parent, c.prev, c.next = n.parent, n, n.next
	if n.next != nil {
		n.next.prev = c
	} else if n.parent != nil {
		n.parent.last = c
	}
	n.next = c
}

// Field is one "key: value" line of front matter.
type Field struct{ Key, Value string }

// File is a parsed source.
type File struct {
	// Root is the Document node. Footnote definitions stay where they are
	// written.
	Root *Node
	// FrontMatter holds the lines of a block between "---" lines at the very
	// start, keys in lower case.
	FrontMatter []Field
	Defects     []diag.Defect
}

// Option changes how a source is parsed.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

type config struct {
	core, noFrontMatter bool
	lim                 diag.Limits
}

// CommonMarkOnly parses CommonMark alone: no extensions and no front matter.
func CommonMarkOnly() Option { return option(func(c *config) { c.core = true }) }

// NoFrontMatter reads a leading "---" block as Markdown.
func NoFrontMatter() Option { return option(func(c *config) { c.noFrontMatter = true }) }

// WithLimits bounds the input: MaxPartSize its size and MaxXMLDepth how deeply
// blocks and emphasis nest, a marker beyond which is read as text.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// maxNesting is the deepest blocks nest whatever the limits say: a document
// cannot show more.
const maxNesting = 100

// Parse reads a source in UTF-8, or in UTF-16 with a byte order mark. Every
// byte sequence is Markdown: the only error is a source beyond MaxPartSize,
// which matches diag.ErrLimit. The time taken is linear in the size.
func Parse(source []byte, opts ...Option) (*File, error) {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	lim := c.lim.WithDefaults()
	if int64(len(source)) > lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: lim.MaxPartSize}
	}
	f := &File{}
	text := f.decode(source)
	if !c.core && !c.noFrontMatter {
		text = f.frontMatter(text)
	}
	p := &parser{core: c.core, maxDepth: min(lim.MaxXMLDepth, lim.Recursion(maxNesting), maxNesting), file: f,
		refs: map[string]reference{}, notes: map[string]bool{}, expandable: max(len(text), 100_000)}
	f.Root = p.blocks(text)
	p.inlines(f.Root)
	return f, nil
}

func (f *File) defect(code, message string, offset int) {
	f.Defects = append(f.Defects, diag.Defect{Code: code, Severity: diag.Repaired, Message: message,
		Location: diag.Location{Offset: int64(offset), HasOffset: true}})
}

// decode gives the text of the source: without a byte order mark, without NUL
// (CommonMark 2.3) and as valid UTF-8.
func (f *File) decode(source []byte) string {
	switch {
	case bytes.HasPrefix(source, []byte{0xEF, 0xBB, 0xBF}):
		source = source[3:]
	case bytes.HasPrefix(source, []byte{0xFF, 0xFE}), bytes.HasPrefix(source, []byte{0xFE, 0xFF}):
		little := source[0] == 0xFF
		units := make([]uint16, (len(source)-2)/2)
		for i := range units {
			a, b := source[2+2*i], source[3+2*i]
			if little {
				a, b = b, a
			}
			units[i] = uint16(a)<<8 | uint16(b)
		}
		source = []byte(string(utf16.Decode(units)))
	}
	s := string(source)
	if !utf8.ValidString(s) {
		at := 0
		for at < len(s) {
			r, n := utf8.DecodeRuneInString(s[at:])
			if r == utf8.RuneError && n == 1 {
				break
			}
			at += n
		}
		f.defect("markdown.encoding-replaced", "bytes that are not UTF-8 are replaced", at)
		s = string([]rune(s)) // one U+FFFD for each byte that is wrong
	}
	return strings.ReplaceAll(s, "\x00", "\uFFFD")
}

// cutLine splits off the first line, ended by LF, CR LF or CR.
func cutLine(s string) (line, rest string) {
	i := strings.IndexAny(s, "\r\n")
	if i < 0 {
		return s, ""
	}
	if s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n' {
		return s[:i], s[i+2:]
	}
	return s[:i], s[i+1:]
}

// frontMatter takes a leading block of "key: value" lines off the source. A
// block that holds other text is Markdown: two thematic breaks around it.
func (f *File) frontMatter(s string) string {
	line, rest := cutLine(s)
	if strings.TrimRight(line, " \t") != "---" {
		return s
	}
	var fields []Field
	for rest != "" {
		line, rest = cutLine(rest)
		t := strings.TrimRight(line, " \t")
		if t == "---" || t == "..." {
			if fields == nil {
				return s
			}
			f.FrontMatter = fields
			return rest
		}
		switch {
		case t == "", t[0] == ' ', t[0] == '\t', t[0] == '#', strings.HasPrefix(t, "- "):
			continue
		}
		key, value, ok := strings.Cut(t, ":")
		if !ok || key == "" || strings.ContainsAny(key, " \t[]()<>*`") || value != "" && value[0] != ' ' && value[0] != '\t' {
			return s
		}
		fields = append(fields, Field{strings.ToLower(key), unquote(strings.TrimSpace(value))})
	}
	return s
}

// unquote reads a quoted YAML scalar.
func unquote(s string) string {
	if len(s) < 2 || s[0] != s[len(s)-1] || s[0] != '"' && s[0] != '\'' {
		return s
	}
	quote := s[0]
	s = s[1 : len(s)-1]
	if quote == '\'' {
		return strings.ReplaceAll(s, "''", "'")
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'u':
			var r rune
			n := 0
			for ; n < 4 && i+1 < len(s) && isHex(s[i+1]); n++ {
				i++
				r = r<<4 | rune(hexValue(s[i]))
			}
			b.WriteRune(r)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
