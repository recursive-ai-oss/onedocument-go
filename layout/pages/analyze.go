package pages

import (
	"strings"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/fieldhook"
	"recursiveai.org/go/onedocument/markup"
)

// What the whole document says before any of it is placed: the order of its
// notes, its bookmarks, its headings, and the lists that have to be built.

type analysis struct {
	// update says that fields other than the page numbers are computed.
	update   bool
	sections []*document.Section
	// parts are the blocks of the body, section by section.
	parts [][]document.Block

	// refs are the note references of the body in order, byRef finds one by
	// its element.
	refs  []*noteInfo
	byRef map[markup.Node]*noteInfo
	// stories are the notes by kind and id.
	footnotes, endnotes map[int]*document.Story

	// fields computes the fields that do not depend on pages.
	fields fieldhook.Engine
	// bookmarks is the paragraph of each bookmark, by its name in lower case.
	bookmarks map[string]markup.Node
	// between are the bookmarks that start in the body before a paragraph.
	between map[markup.Node][]string
	// order counts the paragraphs of the body.
	order    map[markup.Node]int
	headings []heading
	// headerRuns are the runs whose page a header or footer asks for.
	headerRuns []markup.Node
	// rebuild are the fields to build again, by the paragraph each starts in.
	rebuild map[markup.Node]*rebuild
}

type noteInfo struct {
	endnote bool
	id      int
	section int
	// custom is a reference whose mark is the text that follows it.
	custom bool
	// index is the position in refs.
	index int
}

type heading struct {
	para    document.Paragraph
	level   int // from 1
	section int
}

type rebuild struct {
	instr      string
	code       document.FieldCode
	section    int
	start, end markup.Node // paragraphs
	// endItem is the element that ends the field, and tail says that text
	// follows it in its paragraph.
	endItem markup.Node
	tail    bool
}

// Bounds on what a document can ask to be collected.
const (
	maxBookmarks = 100_000
	maxHeadings  = 20_000
	maxFields    = 1000 // open at once
	// maxBuilt bounds the tables of contents and indexes built, each of which
	// lists the whole document.
	maxBuilt = 16
)

// paragraphs visits the paragraphs of blocks in order, those of table cells
// included; top marks one that is not in a table.
func paragraphs(blocks []document.Block, visit func(p document.Paragraph, top bool)) {
	type level struct {
		blocks []document.Block
		top    bool
	}
	stack := []level{{blocks, true}}
	for len(stack) > 0 {
		l := &stack[len(stack)-1]
		if len(l.blocks) == 0 {
			stack = stack[:len(stack)-1]
			continue
		}
		bl, top := l.blocks[0], l.top
		l.blocks = l.blocks[1:]
		switch v := bl.(type) {
		case document.Paragraph:
			visit(v, top)
		case document.Table:
			if len(stack) > maxTableDepth {
				continue
			}
			var inner []document.Block
			for r := range v.Rows() {
				if deletedRow(r.Node()) {
					continue
				}
				for c := range r.Cells() {
					for b := range c.Blocks() {
						inner = append(inner, b)
					}
				}
			}
			stack = append(stack, level{inner, false})
		}
	}
}

func fieldLocked(n markup.Node) bool {
	v, ok := n.Attr(n.NamespaceURI(), "fldLock")
	return ok && v != "0" && v != "false" && v != "off"
}

// simpleField returns the w:fldSimple that holds the run, or the zero Node.
func simpleField(r document.Run) markup.Node {
	if r.IsZero() {
		return markup.Node{}
	}
	if p := r.Node().Parent(); p.LocalName() == "fldSimple" {
		return p
	}
	return markup.Node{}
}

func (a *analysis) scan(d *document.Document) {
	a.byRef = map[markup.Node]*noteInfo{}
	a.bookmarks = map[string]markup.Node{}
	a.order = map[markup.Node]int{}
	a.rebuild = map[markup.Node]*rebuild{}
	a.footnotes, a.endnotes = map[int]*document.Story{}, map[int]*document.Story{}
	for _, s := range d.Footnotes() {
		a.footnotes[s.ID()] = s
	}
	for _, s := range d.Endnotes() {
		a.endnotes[s.ID()] = s
	}

	type open struct {
		instr        strings.Builder
		code         document.FieldCode
		separated    bool
		locked       bool
		start        markup.Node
		top, hasText bool
		section      int
	}
	var stack []*open
	// copied reports content that repeats what stands elsewhere.
	copied := func() bool {
		for _, f := range stack {
			switch f.code.Type {
			case "TOC", "INDEX", "TOA", "REF", "PAGEREF":
				if f.separated {
					return true
				}
			}
		}
		return false
	}
	type noteID struct {
		endnote bool
		id      int
	}
	// A note is shown for the first reference to it.
	cited := map[noteID]bool{}
	mark := func(name string, para markup.Node) {
		name = strings.ToLower(name)
		if _, seen := a.bookmarks[name]; !seen && len(a.bookmarks) < maxBookmarks {
			a.bookmarks[name] = para
		}
	}
	for i, part := range a.parts {
		paragraphs(part, func(p document.Paragraph, top bool) {
			node := p.Node()
			a.order[node] = len(a.order)
			for _, name := range a.between[node] {
				mark(name, node)
			}
			a.scanBookmarks(node, mark)

			for _, it := range p.Items() {
				switch it.Kind {
				case document.FieldBeginItem:
					if len(stack) < maxFields {
						stack = append(stack, &open{locked: fieldLocked(it.Node()), start: node, top: top, section: i})
					}
				case document.FieldInstructionItem:
					if n := len(stack); n > 0 && !stack[n-1].separated && stack[n-1].instr.Len() < 1<<16 {
						stack[n-1].instr.WriteString(it.Text)
					}
				case document.FieldSeparateItem:
					if n := len(stack); n > 0 {
						f := stack[n-1]
						f.code = document.ParseFieldCode(f.instr.String())
						f.separated = true
					}
				case document.FieldEndItem:
					n := len(stack)
					if n == 0 {
						continue
					}
					f := stack[n-1]
					stack = stack[:n-1]
					if !f.separated {
						f.code = document.ParseFieldCode(f.instr.String())
					}
					switch f.code.Type {
					case "TOC", "INDEX", "TOA":
						if f.top && top && !f.locked && (a.update || !f.hasText) && len(stack) == 0 && len(a.rebuild) < maxBuilt {
							r := &rebuild{instr: f.instr.String(), code: f.code, section: f.section, start: f.start, end: node, endItem: it.Node()}
							r.tail = textAfter(p, it.Node())
							a.rebuild[f.start] = r
						}
					}
				case document.TextItem:
					if it.Text != "" {
						for _, f := range stack {
							if f.separated {
								f.hasText = true
							}
						}
					}
				case document.FootnoteReferenceItem, document.EndnoteReferenceItem:
					end := it.Kind == document.EndnoteReferenceItem
					notes := a.footnotes
					if end {
						notes = a.endnotes
					}
					key := noteID{end, it.ID()}
					if notes[it.ID()] == nil || cited[key] || copied() {
						continue
					}
					v, _ := it.Node().Attr(it.Node().NamespaceURI(), "customMarkFollows")
					n := &noteInfo{endnote: end, id: it.ID(), section: i, index: len(a.refs),
						custom: v == "1" || v == "true" || v == "on"}
					cited[key] = true
					a.refs = append(a.refs, n)
					a.byRef[it.Node()] = n
				}
			}
			if level := p.Format().OutlineLevel; level < 9 && len(stack) == 0 && len(a.headings) < maxHeadings &&
				strings.TrimSpace(p.Text()) != "" {
				a.headings = append(a.headings, heading{p, level + 1, i})
			}
		})
	}
}

// scanBookmarks records the bookmarks that start in a paragraph.
func (a *analysis) scanBookmarks(para markup.Node, mark func(string, markup.Node)) {
	for n := range para.Descendants() {
		if n.LocalName() == "bookmarkStart" {
			name, _ := n.Attr(n.NamespaceURI(), "name")
			mark(name, para)
		}
	}
}

// textAfter reports text in a paragraph after an element of it.
func textAfter(p document.Paragraph, end markup.Node) bool {
	seen := false
	for _, it := range p.Items() {
		if it.Node() == end {
			seen = true
		} else if seen && (it.Kind == document.TextItem && it.Text != "" || it.Kind == document.DrawingItem) {
			return true
		}
	}
	return false
}

// number reads a small whole number, 0 when it is none.
func number(s string) int {
	n := 0
	for _, r := range strings.TrimSpace(s) {
		if r < '0' || r > '9' || n > 1<<24 {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}
