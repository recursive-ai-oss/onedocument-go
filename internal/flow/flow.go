// Package flow is the text of a file as a sequence of blocks: what HTML and
// Markdown can say. The readers of those formats produce it and their writers
// take it, so that each hub is walked in one place and each kind of value is
// escaped in one place.
package flow

import (
	"iter"
	"slices"
	"strings"
)

// Document is the whole text.
type Document struct {
	Title, Author, Subject, Keywords, Description string
	// Lang is the language of the text, "" if none is named.
	Lang string
	// Font, Size (half points) and Color are what text is shown in unless a
	// span says otherwise.
	Font  string
	Size  int
	Color string
	// Styles is the formatting of the text of each paragraph style that blocks
	// name, where a document is to be built.
	Styles map[string]Format
	// Blocks is the body.
	Blocks []*Block
	// Notes are the footnotes and endnotes in the order they are referred to.
	Notes []*Note
}

// Note is a footnote or an endnote.
type Note struct {
	Endnote bool
	Blocks  []*Block
}

// Kind says what a Block is.
type Kind uint8

// The block kinds.
const (
	Paragraph Kind = iota
	Table
	// Rule is a thematic break.
	Rule
	// PageBreak ends a page.
	PageBreak
	// Section groups the blocks of a slide or a sheet.
	Section
	// Aside groups the speaker notes of a slide.
	Aside
)

// Block is a block of the text.
type Block struct {
	Kind Kind

	// Heading is 1 to 6 for a heading, else 0.
	Heading int
	// Style is the name of the paragraph's style, "" for the normal one.
	Style string
	// Quote is how deeply the paragraph is quoted.
	Quote int
	// Code marks preformatted text; Lang its language, if the source names one.
	Code bool
	Lang string
	// List places the paragraph in a list.
	List *Item
	// Props is the formatting of the paragraph.
	Props Props
	// Inlines is the content of a paragraph.
	Inlines []*Inline

	// Table is set for Table.
	Table *Grid
	// Blocks holds the content of a Section or an Aside.
	Blocks []*Block
	// Hidden marks a Section the source hides.
	Hidden bool
}

// Props is the formatting of a paragraph. Lengths are twips.
type Props struct {
	// Align is "", "left", "center", "right" or "justify"; left and right are
	// the sides of the page whatever the direction.
	Align                              string
	IndentLeft, IndentRight, FirstLine int
	SpaceBefore, SpaceAfter            int
	// Line is the line spacing in 240ths of a line, 0 for the usual.
	Line                                             int
	RTL, PageBreakBefore                             bool
	Fill                                             string
	BorderTop, BorderLeft, BorderBottom, BorderRight Border
}

// Border is one edge: a width in eighths of a point and an RRGGBB colour. A
// width of 0 draws nothing.
type Border struct {
	Width int
	Color string
}

// Item is the place of a paragraph in a list.
type Item struct {
	// List tells lists apart: the items of one list have the same number.
	List int
	// Level is 0 to 8.
	Level   int
	Ordered bool
	// Number is the value of an item of an ordered list.
	Number int
	// Type is "1", "a", "A", "i" or "I" for ordered lists and "disc",
	// "circle" or "square" for the others.
	Type string
	// Continued marks a further paragraph of an item, which carries no marker.
	Continued bool
	// Task is 1 for an open task item and 2 for a done one.
	Task int
}

// Grid is a table.
type Grid struct {
	Rows []*Row
	// Make, if set, stands in place of Rows and makes the rows one at a time,
	// so that a large table is never held as cells all at once. Every call
	// gives the same rows, none of them a header, and each row has cells up to
	// the last of Widths.
	Make iter.Seq[*Row]
	// Widths are the widths of the columns in twips; 0 is unknown.
	Widths []int
	// Width and Percent are the preferred width of the table, in twips or in
	// hundredths of a percent.
	Width, Percent int
	Align          string
	// Border is drawn around and between the cells.
	Border Border
}

// All is the rows of the table, whether it holds them or makes them.
func (g *Grid) All() iter.Seq[*Row] {
	if g.Make != nil {
		return g.Make
	}
	return slices.Values(g.Rows)
}

// Row is a row of a table.
type Row struct {
	Header bool
	Cells  []*Cell
}

// Cell is a cell of a table. Cells covered by a span are not listed.
type Cell struct {
	Column, ColSpan, RowSpan int
	Blocks                   []*Block
	Header                   bool
	// Numeric marks a number, which lines up on the right.
	Numeric bool
	Fill    string
	// VAlign is "", "top", "center" or "bottom".
	VAlign  string
	Border  Border
	Padding int
}

// InlineKind says what an Inline is.
type InlineKind uint8

// The inline kinds.
const (
	Text InlineKind = iota
	// Break is a line break.
	Break
	Picture
	// NoteRef refers to a note of the document.
	NoteRef
	// Anchor names a place; Text is the name.
	Anchor
	// Math is the linear text of an equation.
	Math
)

// Inline is a piece of a paragraph.
type Inline struct {
	Kind InlineKind
	Text string
	Format
	// Link is the hyperlink the piece is part of, or nil. Pieces of one link
	// share the pointer.
	Link *Link
	// Image is set for Picture.
	Image *Image
	// Note indexes Document.Notes for NoteRef.
	Note int
	// Ruby is the phonetic guide over Text.
	Ruby string

	joined *strings.Builder // holds Text while AddText appends to it
}

// Format is the formatting of text.
type Format struct {
	Bold, Italic, Underline, Strike bool
	// Mono marks text in a font of one width, which Markdown writes as code.
	Mono, Caps, SmallCaps, RTL bool
	// Vert is 1 for superscript and -1 for subscript.
	Vert int
	// Color and Fill are RRGGBB, "" for none.
	Color, Fill string
	// Size is in half points, 0 for the usual.
	Size int
	Font string
	Lang string
}

// Link is a hyperlink: an address, a place in the text, or both.
type Link struct {
	URL, Anchor, Title string
}

// Image is a picture.
type Image struct {
	Data        []byte
	ContentType string
	Ext         string
	Alt         string
	// Width and Height are in pixels at 96 to the inch, 0 if unknown.
	Width, Height int
}

// AddText appends text in a format, joining it to the last piece where nothing
// differs.
func (b *Block) AddText(s string, f Format, link *Link) {
	if s == "" {
		return
	}
	if n := len(b.Inlines); n > 0 {
		if last := b.Inlines[n-1]; last.Kind == Text && last.Format == f && last.Link == link && last.Ruby == "" {
			// Joined in a buffer: a long run of short pieces must not copy the
			// text once for each.
			if last.joined == nil || last.joined.String() != last.Text {
				last.joined = &strings.Builder{}
				last.joined.WriteString(last.Text)
			}
			last.joined.WriteString(s)
			last.Text = last.joined.String()
			return
		}
	}
	b.Inlines = append(b.Inlines, &Inline{Kind: Text, Text: s, Format: f, Link: link})
}

// Empty reports whether a paragraph shows nothing.
func (b *Block) Empty() bool {
	for _, in := range b.Inlines {
		switch in.Kind {
		case Anchor:
		case Text:
			if in.Text != "" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// PlainText is the text of the pieces of a paragraph.
func (b *Block) PlainText() string {
	var out []byte
	for _, in := range b.Inlines {
		switch in.Kind {
		case Text, Math:
			out = append(out, in.Text...)
		case Break:
			out = append(out, ' ')
		}
	}
	return string(out)
}
