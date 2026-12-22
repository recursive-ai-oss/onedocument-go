package equation

import (
	"iter"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// Namespace is that of Office Math elements. Documents of the Strict class use
// another one, which is read the same way.
const Namespace = "http://schemas.openxmlformats.org/officeDocument/2006/math"

const (
	nsM  = Namespace
	nsW  = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsMC = "http://schemas.openxmlformats.org/markup-compatibility/2006"
)

// MaxDepth is how deep objects may nest. Layout and the linear form leave out
// what lies below.
const MaxDepth = 64

// Kind says what an [Item] is.
type Kind uint8

// The kinds of item. Unknown is an element this package does not know.
const (
	Unknown Kind = iota
	Run
	Accent
	Bar
	Box
	BorderBox
	Delimiter
	EquationArray
	Fraction
	Function
	GroupChar
	LowerLimit
	UpperLimit
	Matrix
	Nary
	Phantom
	Radical
	PreScript
	Subscript
	SubSuperscript
	Superscript
	numKinds
)

var kindNames = [numKinds]string{"", "r", "acc", "bar", "box", "borderBox", "d", "eqArr", "f", "func", "groupChr",
	"limLow", "limUpp", "m", "nary", "phant", "rad", "sPre", "sSub", "sSubSup", "sSup"}

// String returns the local name of the element of the kind, "" for Unknown.
func (k Kind) String() string {
	if k >= numKinds {
		return ""
	}
	return kindNames[k]
}

var kinds = func() map[string]Kind {
	m := map[string]Kind{}
	for k := Run; k < numKinds; k++ {
		m[kindNames[k]] = k
	}
	return m
}()

// Arg is a list of items: the content of an equation or an argument of an
// object. The zero value is empty.
type Arg struct{ node markup.Node }

// Node returns the element of the list.
func (a Arg) Node() markup.Node { return a.node }

// IsZero reports whether there is no such argument.
func (a Arg) IsZero() bool { return a.node.IsZero() }

// Size is the change of the size of the argument, from -2 (two steps smaller) to
// 2, 0 when nothing states one (m:argSz).
func (a Arg) Size() int {
	v, _ := strconv.Atoi(val(child(child(a.node, "argPr"), "argSz")))
	return max(-2, min(v, 2))
}

// Items iterates over the items in order. Content controls, hyperlinks and
// tracked insertions are looked through, and deleted content is left out.
func (a Arg) Items() iter.Seq[Item] {
	return func(yield func(Item) bool) {
		c := a.node.FirstElement()
		for !c.IsZero() {
			descend := false
			switch name := c.Name(); name.Space {
			case nsM:
				switch {
				case name.Local == "oMath":
					descend = true
				case strings.HasSuffix(name.Local, "Pr"):
				default:
					if !yield(Item{c, kinds[name.Local]}) {
						return
					}
				}
			case nsW:
				switch name.Local {
				case "ins", "moveTo", "sdt", "sdtContent", "smartTag", "customXml", "hyperlink", "fldSimple":
					descend = true
				}
			case nsMC:
				if name.Local == "AlternateContent" {
					branch := c.Child(nsMC, "Fallback")
					if branch.IsZero() {
						branch = c.Child(nsMC, "Choice")
					}
					if first := branch.FirstElement(); !first.IsZero() {
						c = first
						continue
					}
				}
			default:
				if !yield(Item{c, Unknown}) {
					return
				}
			}
			if descend {
				if first := c.FirstElement(); !first.IsZero() {
					c = first
					continue
				}
			}
			// The next element, climbing out of what was looked into.
			for !c.IsZero() {
				parent := c.Parent()
				if parent.Name().Space == nsMC && parent != a.node {
					// Out of the branch of an AlternateContent.
					if next := c.NextElement(); !next.IsZero() {
						c = next
						break
					}
					c = parent.Parent()
					parent = c.Parent()
				}
				if next := c.NextElement(); !next.IsZero() {
					c = next
					break
				}
				if parent == a.node || parent.IsZero() {
					return
				}
				c = parent
			}
		}
	}
}

// Equation is an m:oMath element.
type Equation struct{ Arg }

// Of returns the equation of an m:oMath element, the zero Equation for any other
// node.
func Of(n markup.Node) Equation {
	if !n.Is(nsM, "oMath") {
		return Equation{}
	}
	return Equation{Arg{n}}
}

// Found is an equation where it stands.
type Found struct {
	Equation
	// Display reports an equation in an m:oMathPara, which stands on a line of
	// its own. Justification is what that element states ("left", "right",
	// "center" or "centerGroup"), "" when it states nothing.
	Display       bool
	Justification string
}

func found(n markup.Node) Found {
	f := Found{Equation: Of(n)}
	if p := n.Parent(); p.Is(nsM, "oMathPara") {
		f.Display = true
		f.Justification = val(child(child(p, "oMathParaPr"), "jc"))
	}
	return f
}

// Find returns the equations at and below a node, in document order. Deleted
// ones are included.
func Find(n markup.Node) []Found {
	if n.Is(nsM, "oMath") {
		return []Found{found(n)}
	}
	var out []Found
	for c := range n.Descendants() {
		if !c.Is(nsM, "oMath") {
			continue
		}
		// An equation inside an equation belongs to the outer one.
		if p := c.Parent().Name(); p.Space == nsM && p.Local != "oMathPara" {
			continue
		}
		if inFallback(c, n) {
			continue
		}
		out = append(out, found(c))
	}
	return out
}

// inFallback reports a node in the fallback of an AlternateContent that also has
// a choice, so that it is not met twice.
func inFallback(n, stop markup.Node) bool {
	for i := 0; i < 8 && !n.IsZero() && n != stop; i, n = i+1, n.Parent() {
		if n.Is(nsMC, "Fallback") && !n.Parent().Child(nsMC, "Choice").IsZero() {
			return true
		}
	}
	return false
}

// Item is one object or run of an argument.
type Item struct {
	node markup.Node
	kind Kind
}

// Node returns the element of the item.
func (i Item) Node() markup.Node { return i.node }

// Kind says what the item is.
func (i Item) Kind() Kind { return i.kind }

// IsZero reports whether there is no item.
func (i Item) IsZero() bool { return i.node.IsZero() }

// Arg returns the argument of the given element name: "e", "num", "den", "sub",
// "sup", "deg", "lim" or "fName".
func (i Item) Arg(name string) Arg { return Arg{child(i.node, name)} }

// Elements returns the arguments of a delimiter or an equation array.
func (i Item) Elements() []Arg { return args(i.node) }

// Rows returns the rows of a matrix, each a list of cells.
func (i Item) Rows() [][]Arg {
	var out [][]Arg
	for c := range i.node.Elements() {
		if c.Is(nsM, "mr") {
			out = append(out, args(c))
		}
	}
	return out
}

func args(n markup.Node) []Arg {
	var out []Arg
	for c := range n.Elements() {
		if c.Is(nsM, "e") {
			out = append(out, Arg{c})
		}
	}
	return out
}

// Text returns the characters of a run, "" for other items.
func (i Item) Text() string {
	if i.kind != Run {
		return ""
	}
	var first string
	var more strings.Builder
	n := 0
	for c := range i.node.Elements() {
		if name := c.Name(); name.Local == "t" && (name.Space == nsM || name.Space == nsW) {
			if n == 0 {
				first = c.Text()
			} else {
				if n == 1 {
					more.WriteString(first)
				}
				more.WriteString(c.Text())
			}
			n++
		}
	}
	if n > 1 {
		return more.String()
	}
	return first
}

func child(n markup.Node, local string) markup.Node { return n.Child(nsM, local) }

func val(n markup.Node) string {
	v, _ := n.Attr(nsM, "val")
	return v
}
