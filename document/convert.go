package document

import (
	"iter"
	"slices"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// FromPackage reads a word-processing document from a package that is already
// open, such as one a converter has built. The document works on the package
// itself: what is saved from either is the same.
func FromPackage(pkg *opc.Package, opts ...Option) (*Document, error) {
	return fromPackage(pkg, newConfig(opts))
}

// AllRuns iterates over every run of the paragraph in order, those of deleted
// and moved-away text included, which [Paragraph.Runs] leaves out. It does not
// go into the text boxes a run anchors.
func (p Paragraph) AllRuns() iter.Seq[Run] {
	return func(yield func(Run) bool) {
		var stack []markup.Node
		push := func(n markup.Node) {
			from := len(stack)
			for c := range n.Elements() {
				stack = append(stack, c)
			}
			slices.Reverse(stack[from:])
		}
		push(p.node)
		for len(stack) > 0 {
			n := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !n.Is(nsW, "r") {
				push(n)
			} else if !yield(Run{p, n}) {
				return
			}
		}
	}
}
