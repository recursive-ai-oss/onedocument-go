package document

import (
	"iter"
)

// ItemsWithDeletions is [Paragraph.Items] together with the text and field
// codes of tracked deletions, which Items leaves out. A converter that keeps
// tracked changes reads these; whether a run is deleted shows in the elements
// around it.
func (p Paragraph) ItemsWithDeletions() iter.Seq2[Run, Item] {
	return func(yield func(Run, Item) bool) {
		pending := pushKids(nil, p.node)
		for len(pending) > 0 {
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if w := wrapped(n); !w.IsZero() {
				pending = pushKids(pending, w)
				continue
			}
			switch name := n.Name(); {
			case name.Space == nsW && (name.Local == "del" || name.Local == "moveFrom"):
				pending = pushKids(pending, n)
			case name.Space == nsW && name.Local == "r":
				r := Run{p, n}
				for it := range r.items(true) {
					if !yield(r, it) {
						return
					}
				}
			case name.Space == nsM && (name.Local == "oMath" || name.Local == "oMathPara"):
				if !yield(Run{}, Item{Kind: MathItem, d: p.d, part: p.part, node: n}) {
					return
				}
			}
		}
	}
}
