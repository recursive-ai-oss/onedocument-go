package mailmerge

import (
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

const (
	nsW   = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsR   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsWP  = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	nsA   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsPic = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	nsMC  = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsW14 = "http://schemas.microsoft.com/office/word/2010/wordml"
)

// maxFieldDepth bounds how deeply fields, and text boxes, nest.
const maxFieldDepth = 32

func isW(n markup.Node, local string) bool { return n.Is(nsW, local) }

// wName returns the local name of an element of the main namespace, else "".
func wName(n markup.Node) string {
	if n.Name().Space == nsW {
		return n.LocalName()
	}
	return ""
}

func wAttr(n markup.Node, local string) string {
	v, ok := n.Attr(nsW, local)
	if !ok {
		v, _ = n.Attr("", local)
	}
	return v
}

// prefix returns the prefix of an element with its colon.
func prefix(n markup.Node) string {
	if p := n.Prefix(); p != "" {
		return p + ":"
	}
	return ""
}

// field is a field of the story being merged.
type field struct {
	simple          markup.Node
	begin, sep, end markup.Node
	code            []codeItem
	nested          []item // what stands in the result
	resultRPr       string
	hasResult       bool
	inCode          bool
	lastPara        markup.Node
}

// codeItem is one piece of the instruction of a complex field.
type codeItem struct {
	field *field
	rPr   string
	node  markup.Node // w:instrText or other run content
	brk   bool        // a paragraph ends; pPr is its properties
	pPr   string
}

// item is something of a story that the merge visits, in reading order.
type item struct {
	field *field
	note  markup.Node // a reference to a footnote, endnote or comment
	box   markup.Node // the content of a text box
}

func rPrOf(run markup.Node) string {
	if x := run.Child(nsW, "rPr"); !x.IsZero() {
		return string(x.XML())
	}
	return ""
}

func pPrOf(p markup.Node) string {
	if x := p.Child(nsW, "pPr"); !x.IsZero() {
		return string(x.XML())
	}
	return ""
}

func paragraphOf(n markup.Node) markup.Node {
	for ; !n.IsZero(); n = n.Parent() {
		if isW(n, "p") {
			return n
		}
	}
	return markup.Node{}
}

// descendants yields the elements below n that Word reads as its content, in
// reading order, without recursion.
func descendants(n markup.Node, visit func(markup.Node) (descend bool)) {
	var stack []markup.Node
	push := func(n markup.Node) {
		mark := len(stack)
		for c := range n.Elements() {
			stack = append(stack, c)
		}
		slices.Reverse(stack[mark:])
	}
	push(n)
	for len(stack) > 0 {
		c := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if visit(c) {
			push(c)
		}
	}
}

// splitRuns gives every field character a run of its own, and instruction text
// one apart from other content, so that fields can be cut out whole runs at a
// time.
func splitRuns(root markup.Node) error {
	var runs []markup.Node
	for n := range root.Descendants() {
		if n.Kind() == markup.ElementNode && isW(n, "r") {
			runs = append(runs, n)
		}
	}
	kind := func(n markup.Node) int {
		switch wName(n) {
		case "fldChar":
			return 1
		case "instrText":
			return 2
		}
		return 3
	}
	for _, r := range runs {
		var groups [][]markup.Node
		last, special := 0, false
		for c := range r.Elements() {
			if isW(c, "rPr") {
				continue
			}
			k := kind(c)
			special = special || k != 3
			if k == 1 || k != last {
				groups = append(groups, nil)
			}
			last = k
			groups[len(groups)-1] = append(groups[len(groups)-1], c)
		}
		if !special || len(groups) < 2 {
			continue
		}
		rPr, q := rPrOf(r), r.QName()
		at := r
		for _, g := range groups[1:] {
			next, err := at.InsertXMLAfter("<" + q + ">" + rPr + "</" + q + ">")
			if err != nil {
				return err
			}
			for _, c := range g {
				if err := next.AppendChild(c); err != nil {
					return err
				}
			}
			at = next
		}
	}
	return nil
}

// scan reads the fields of a story, with the references to notes and the text
// boxes, in reading order. A field that is not closed, and a field end that
// closes nothing, are reported and left alone.
func (m *merger) scan(root markup.Node, part string) ([]item, error) {
	var top []item
	var open []*field
	var tooDeep error
	add := func(it item) {
		switch {
		case len(open) == 0:
			top = append(top, it)
		case !open[len(open)-1].inCode:
			f := open[len(open)-1]
			f.nested = append(f.nested, it)
		}
	}
	// code appends to the instruction of the innermost field that is reading
	// one, noting the ends of paragraphs.
	code := func(c codeItem, at markup.Node) {
		f := open[len(open)-1]
		p := paragraphOf(at)
		if !f.lastPara.IsZero() && p != f.lastPara {
			f.code = append(f.code, codeItem{brk: true, pPr: pPrOf(f.lastPara)})
		}
		f.lastPara = p
		f.code = append(f.code, c)
	}
	inCode := func() bool { return len(open) > 0 && open[len(open)-1].inCode }
	begin := func(f *field, at markup.Node) {
		if len(open) >= maxFieldDepth {
			tooDeep = &diag.LimitError{Limit: "MaxFieldDepth", Max: maxFieldDepth, Location: diag.Location{Part: part}}
			return
		}
		if inCode() {
			code(codeItem{field: f}, at)
		} else {
			add(item{field: f})
		}
		open = append(open, f)
	}
	var walk func(n markup.Node, depth int)
	walk = func(n markup.Node, depth int) {
		descendants(n, func(c markup.Node) bool {
			if tooDeep != nil {
				return false
			}
			if c.Name().Space == nsMC && c.LocalName() == "Fallback" {
				return false
			}
			switch wName(c) {
			case "del", "moveFrom", "pPr", "rPr", "sdtPr", "sdtEndPr", "tblPr", "trPr", "tcPr":
				return false
			case "fldSimple":
				f := &field{simple: c, inCode: false, hasResult: true}
				if r := c.Child(nsW, "r"); !r.IsZero() {
					f.resultRPr = rPrOf(r)
				}
				n := len(open)
				begin(f, c)
				if len(open) == n {
					return false
				}
				if depth < maxFieldDepth {
					walk(c, depth+1)
				}
				for i := len(open) - 1; i >= 0; i-- {
					if open[i] == f {
						open = slices.Delete(open, i, i+1)
						break
					}
				}
				return false
			case "r":
				for x := range c.Elements() {
					switch wName(x) {
					case "rPr":
					case "fldChar":
						switch wAttr(x, "fldCharType") {
						case "begin":
							begin(&field{begin: x, inCode: true}, x)
						case "separate":
							if len(open) > 0 && open[len(open)-1].simple.IsZero() {
								open[len(open)-1].inCode, open[len(open)-1].sep = false, x
							}
						case "end":
							if len(open) == 0 || !open[len(open)-1].simple.IsZero() {
								m.report("mailmerge.field-unbalanced", diag.Dropped, part, x, "a field ends that did not begin")
								continue
							}
							open[len(open)-1].end = x
							open = open[:len(open)-1]
						}
					case "instrText":
						if inCode() {
							code(codeItem{rPr: rPrOf(c), node: x}, x)
						}
					default:
						if inCode() {
							code(codeItem{rPr: rPrOf(c), node: x}, x)
							continue
						}
						for i := len(open) - 1; i >= 0 && !open[i].inCode && !open[i].hasResult; i-- {
							open[i].resultRPr, open[i].hasResult = rPrOf(c), true
						}
						switch wName(x) {
						case "footnoteReference", "endnoteReference", "commentReference":
							add(item{note: x})
						}
						if wName(x) == "" || wName(x) == "drawing" || wName(x) == "pict" || wName(x) == "object" {
							for d := range x.Descendants() {
								if d.Kind() == markup.ElementNode && isW(d, "txbxContent") && !nestedBox(d, x) {
									add(item{box: d})
								}
							}
						}
					}
				}
				return false
			}
			return true
		})
	}
	walk(root, 0)
	if tooDeep != nil {
		return nil, tooDeep
	}
	if len(open) > 0 {
		// The fields that are not closed, and what stands in them, stay as
		// written; what came before them is merged.
		f := open[0]
		m.report("mailmerge.field-unbalanced", diag.Dropped, part, f.begin, "a field is not closed")
		top = slices.DeleteFunc(top, func(it item) bool { return it.field == f })
	}
	return top, nil
}

// nestedBox reports whether a text box stands inside another one below top.
func nestedBox(box, top markup.Node) bool {
	for n := box.Parent(); !n.IsZero() && n != top; n = n.Parent() {
		if isW(n, "txbxContent") {
			return true
		}
	}
	return false
}
