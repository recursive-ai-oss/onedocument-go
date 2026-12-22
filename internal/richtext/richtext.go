// Package richtext reads fragments of HTML and Markdown into a small model of
// paragraphs and formatted runs, which a document can then be given. It is not
// a full importer: what it does not carry over it names, and keeps the text of.
package richtext

import (
	"slices"
	"strings"
)

// Block is a paragraph.
type Block struct {
	// Heading is 1 to 6 for a heading and 0 otherwise.
	Heading int
	Quote   bool
	// List is set for a list item.
	List *Item
	Runs []Run
}

// Item places a paragraph in a list.
type Item struct {
	// List numbers the outermost lists of the fragment from 0.
	List  int
	Level int // from 0 to 8
	// Ordered says whether the list at this level is numbered.
	Ordered bool
}

// Run is text of one format. A line break is "\n" in Text.
type Run struct {
	Text                            string
	Bold, Italic, Underline, Strike bool
	Code                            bool
	Link                            string // the target, when allowed
}

// Result is what a fragment reads as.
type Result struct {
	Blocks []Block
	// Dropped names what was left out, each once.
	Dropped []string
}

// Options says which links to keep and bounds the reading.
type Options struct {
	// Link reports whether a link target may be kept.
	Link func(url string) bool
	// MaxBytes is the longest fragment read; a longer one reads as nothing and
	// is named in Dropped.
	MaxBytes int
}

const maxDepth = 64

// builder collects blocks, collapsing white space as HTML does.
type builder struct {
	o       Options
	res     Result
	cur     Block
	started bool // cur holds content
	space   bool // a collapsed space is pending
	pre     int
}

func (b *builder) drop(what string) {
	if !slices.Contains(b.res.Dropped, what) && len(b.res.Dropped) < 16 {
		b.res.Dropped = append(b.res.Dropped, what)
	}
}

// flush ends the current paragraph.
func (b *builder) flush() {
	if b.started {
		if b.pre > 0 && len(b.cur.Runs) > 0 {
			last := &b.cur.Runs[len(b.cur.Runs)-1]
			last.Text = strings.TrimSuffix(last.Text, "\n")
		}
		b.res.Blocks = append(b.res.Blocks, b.cur)
	}
	b.cur.Runs, b.started, b.space = nil, false, false
}

func (b *builder) add(r Run) {
	if n := len(b.cur.Runs); n > 0 {
		last := b.cur.Runs[n-1]
		last.Text = r.Text
		if last == r {
			b.cur.Runs[n-1].Text += r.Text
			return
		}
	}
	b.cur.Runs = append(b.cur.Runs, r)
}

// text adds character data with the format of f.
func (b *builder) text(s string, f Run) {
	if b.pre > 0 {
		if s != "" {
			f.Text, b.started = s, true
			b.add(f)
		}
		return
	}
	words := strings.FieldsFunc(s, isSpace)
	if len(words) == 0 {
		b.space = b.space || s != ""
		return
	}
	lead := b.space || isSpace(rune(s[0]))
	if lead && b.started && !b.afterBreak() {
		// A space between two formats belongs to neither.
		prev := b.cur.Runs[len(b.cur.Runs)-1]
		space := f
		if prev.Bold != f.Bold || prev.Italic != f.Italic || prev.Underline != f.Underline ||
			prev.Strike != f.Strike || prev.Code != f.Code || prev.Link != f.Link {
			space = Run{}
		}
		space.Text = " "
		b.add(space)
	}
	f.Text, b.started = strings.Join(words, " "), true
	b.add(f)
	b.space = isSpace(rune(s[len(s)-1]))
}

func (b *builder) afterBreak() bool {
	n := len(b.cur.Runs)
	return n > 0 && strings.HasSuffix(b.cur.Runs[n-1].Text, "\n")
}

func (b *builder) lineBreak(f Run) {
	f.Text, b.started, b.space = "\n", true, false
	b.add(f)
}

// isSpace reports HTML's ASCII white space.
func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f'
}

func (b *builder) link(f *Run, url string) {
	if url == "" {
		return
	}
	if b.o.Link != nil && b.o.Link(url) {
		f.Link = url
		return
	}
	b.drop("a link to a target that is not allowed")
}
