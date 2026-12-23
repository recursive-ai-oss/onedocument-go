package spreadsheet

import (
	"iter"

	"recursiveai.org/go/onedocument/markup"
)

// everyAnchor returns the children of the root of a drawing and, for an
// mc:AlternateContent among them, those of each of its branches: an edit that
// moves cells moves every alternative, whichever a reader takes.
func everyAnchor(root markup.Node) iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) {
		// A stack of the next node at each level: nothing recurses on the
		// nesting of the input.
		stack := []markup.Node{root.FirstElement()}
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			if n.IsZero() {
				stack = stack[:len(stack)-1]
				continue
			}
			stack[len(stack)-1] = n.NextElement()
			switch {
			case n.Is(markup.CompatibilityNamespace, "AlternateContent"),
				n.Is(markup.CompatibilityNamespace, "Choice"), n.Is(markup.CompatibilityNamespace, "Fallback"):
				stack = append(stack, n.FirstElement())
			case !yield(n):
				return
			}
		}
	}
}

// editDrawings calls f with the root element (xdr:wsDr) of each drawing of the
// sheet, the pictures, shapes and charts that lie over its cells. When f
// reports that it changed the tree, the drawing is written again; otherwise the
// part stays as it was. A sheet without drawings does not call f.
func (s *Sheet) editDrawings(f func(root markup.Node) (changed bool)) error {
	if err := s.Load(); err != nil {
		return err
	}
	for _, part := range s.related(relDrawing) {
		x, err := s.wb.xml(part)
		if err != nil {
			return err
		}
		if f(x.root()) {
			x.touch()
		}
	}
	return nil
}
