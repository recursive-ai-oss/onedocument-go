package template

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
)

// A binder connects the engine to one file format. It gives the engine each
// story of the document as a tree of nodes whose leaves (units) hold text, and
// builds a file from the tree the engine returns. The engine knows nothing
// else about the format.
type binder interface {
	// stories returns the trees to parse, in the order defects are listed in.
	// Trees that hang from a segment are not listed again.
	stories() []*node
	// span says what a block covers. a and b are the units holding its opening
	// and closing tags, and hint is its scope option or "".
	span(hint string, a, b *node) (span, bool)
	// render writes the file for one rendering.
	render(r *run, w io.Writer) error
}

// A binder that is a scopeRefuser chooses what is reported for a scope it
// cannot use. The scope the structure implies is then used; with confine the
// block stays in the unit of its opening tag, and the text of the other units
// up to its closing tag is left out.
type scopeRefuser interface {
	refuse(hint string, a, b *node) (code, message string, confine bool)
}

type role uint8

const (
	roleNone role = iota
	roleTable
	roleRow
	roleCell
)

// node is a container of nodes, or a unit: one run of text that tags cannot
// reach out of, such as a paragraph.
type node struct {
	unit   bool
	role   role
	kids   []*node
	parent *node
	index  int // of this node in parent.kids

	segments []segment // of a unit
	// keep marks a unit that stays even when it holds only block tags.
	keep bool
	loc  diag.Location
	size int // bytes of markup a copy adds, for MaxOutputSize
	ref  any // the binder's

	// Set by parsing.
	tokens   []token
	lo, hi   int // the positions the node covers: [lo, hi)
	blockTag bool
	blocks   []*block // anchored here: they repeat ranges of kids or of tokens
}

func (n *node) add(kids ...*node) {
	for _, k := range kids {
		k.parent, k.index = n, len(n.kids)
		n.kids = append(n.kids, k)
	}
}

// segment is a piece of a unit: text, or an object that is copied whole.
type segment struct {
	text   string
	object bool
	keeps  bool    // the object keeps a unit of block tags from vanishing
	subs   []*node // stories inside the object, rendered where it is
	ref    any     // the binder's
	size   int     // bytes of markup an object repeats
}

// span is what a block repeats.
type span struct {
	inline bool // the tokens between the tags, inside one unit
	parent *node
	first  int // indexes of parent.kids
	last   int
	// whole repeats the kids entirely. Otherwise, when the first or last is a
	// unit, what stands before the opening tag or after the closing one is not
	// repeated.
	whole bool
	// section marks copies that need a section break between them.
	section bool
}

// commonParent returns the deepest container holding both nodes.
func commonParent(a, b *node) *node {
	seen := map[*node]bool{}
	for p := a.parent; p != nil; p = p.parent {
		seen[p] = true
	}
	for p := b.parent; p != nil; p = p.parent {
		if seen[p] {
			return p
		}
	}
	return nil
}

// childOf returns the kid of p that is n or holds it.
func childOf(p, n *node) *node {
	for n.parent != p {
		n = n.parent
	}
	return n
}

// out is a node of a rendering.
type out struct {
	src    *node
	kids   []*out
	pieces []piece // of a unit
	// sectionBreak ends a section after this node.
	sectionBreak bool
	// in are the passes of loops a container was rendered in, outermost first.
	in []pass
}

// pass is one pass of a loop.
type pass struct {
	loop  *block
	index int
}

type pieceKind uint8

const (
	pieceText pieceKind = iota
	pieceObject
	pieceLink
	pieceImage
	pieceHTML
	pieceMarkdown
	pieceBreak // between two paragraphs of an include
)

// piece is part of a rendered unit. Its formatting is that of the segment it
// comes from.
type piece struct {
	kind  pieceKind
	seg   int
	text  string // of text and links
	url   string
	subs  [][]*out // the renderings of the segment's stories
	value value    // of an output, image, HTML or Markdown tag
	opts  map[string]string
	// failed is set when value is the error an expression gave.
	failed bool
}
