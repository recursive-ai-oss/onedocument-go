package document

import (
	"iter"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// storyEvent is an element met by storyElements, on the way in or on the way out.
type storyEvent struct {
	node  markup.Node
	leave bool
}

// storyElements visits the elements below n in reading order, each once on the way in
// and, after its content, once on the way out. It sees what Word reads of one
// story: the branch of mc:AlternateContent that applies, and not deleted or
// moved-away content, properties or the text boxes of drawings, which are
// stories of their own. It does not recurse.
func storyElements(n markup.Node) iter.Seq[storyEvent] {
	return func(yield func(storyEvent) bool) {
		var stack []storyEvent
		push := func(n markup.Node) {
			mark := len(stack)
			for c := range kids(n) {
				switch wName(c) {
				case "del", "moveFrom", "pPr", "rPr", "sdtPr", "sdtEndPr", "tblPr", "trPr", "tcPr", "txbxContent":
					continue
				}
				stack = append(stack, storyEvent{node: c})
			}
			for i, j := mark, len(stack)-1; i < j; i, j = i+1, j-1 {
				stack[i], stack[j] = stack[j], stack[i]
			}
		}
		push(n)
		for len(stack) > 0 {
			e := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !yield(e) {
				return
			}
			if !e.leave {
				stack = append(stack, storyEvent{node: e.node, leave: true})
				push(e.node)
			}
		}
	}
}

// paragraphOf returns the paragraph that holds n, or the zero Paragraph.
func (d *Document) paragraphOf(part *opc.Part, n markup.Node) Paragraph {
	for n = n.Parent(); !n.IsZero(); n = n.Parent() {
		if isW(n, "p") {
			return Paragraph{d, part, n}
		}
	}
	return Paragraph{}
}

// positionOf returns the place where n, an element inside a paragraph, begins.
// A place outside every paragraph is the zero Position.
func (d *Document) positionOf(part *opc.Part, n markup.Node) Position {
	p := d.paragraphOf(part, n)
	if p.IsZero() {
		return Position{}
	}
	offset := 0
	for e := range storyElements(p.node) {
		if e.node == n {
			return Position{p, offset}
		}
		if e.leave {
			continue
		}
		switch parent := e.node.Parent(); {
		case isW(parent, "r"):
			r := Run{p, parent}
			for it := range r.Items() {
				if it.node == e.node {
					offset += it.Len()
					break
				}
			}
		case isMathRoot(e.node):
			offset++
		}
	}
	return Position{p, offset}
}

func isMathRoot(n markup.Node) bool {
	name := n.Name()
	return name.Space == nsM && (name.Local == "oMath" || name.Local == "oMathPara") && n.Parent().Name().Space != nsM
}

// runBoundary returns the element before which markup is inserted to stand at
// the position: a child of the paragraph or of a wrapper in it, or the zero
// Node for the end of the paragraph. Runs are split as needed.
func runBoundary(at Position) (markup.Node, error) {
	p := at.Paragraph
	if p.IsZero() {
		return markup.Node{}, invalid("docx.position", "the position has no paragraph")
	}
	if n := p.Len(); at.Offset < 0 || at.Offset > n {
		return markup.Node{}, invalid("docx.position", "the offset "+itoa(at.Offset)+" is outside the paragraph")
	}
	if at.Offset == p.Len() {
		return markup.Node{}, nil
	}
	if err := splitAt(p, at.Offset); err != nil {
		return markup.Node{}, err
	}
	offset := 0
	for _, u := range units(p) {
		if offset >= at.Offset && u.length > 0 {
			return u.node, nil
		}
		offset += u.length
	}
	return markup.Node{}, nil
}

// insertAt puts the fragment at the position and returns its first element.
func insertAt(at Position, fragment string) (markup.Node, error) {
	before, err := runBoundary(at)
	if err != nil {
		return markup.Node{}, err
	}
	if before.IsZero() {
		return at.Paragraph.node.AppendXML(fragment)
	}
	return before.InsertXMLBefore(fragment)
}

// end returns the position after the last character of a paragraph.
func (p Paragraph) end() Position { return Position{p, p.Len()} }
