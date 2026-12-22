package richtext

import (
	"strings"

	"recursiveai.org/go/onehtml"
)

// HTML reads a fragment as the content of a body element (HTML Standard,
// 13.4). Elements are let through by name: paragraphs, headings, the inline
// formats, links, line breaks, block quotes, preformatted text and lists.
func HTML(s string, o Options) Result {
	b := &builder{o: o}
	if o.MaxBytes > 0 && len(s) > o.MaxBytes {
		b.drop("a fragment over the size limit")
		return b.res
	}
	doc, err := onehtml.ParseFragmentBytes([]byte(s), onehtml.FragmentContext{Namespace: onehtml.HTML, Name: "body"},
		onehtml.WithLimits(onehtml.Limits{MaxDepth: maxDepth}))
	if err != nil {
		b.drop("a fragment over the nesting limit")
		return b.res
	}
	h := &htmlReader{builder: b}
	// The parser may give the fragment's nodes under an html element of its own.
	top := doc.Root()
	if e := doc.DocumentElement(); e.Valid() && e.Synthetic() && e.Name() == "html" {
		top = e
	}
	for c := range top.Children() {
		h.node(c, Run{}, 0)
	}
	b.flush()
	return b.res
}

type htmlReader struct {
	*builder
	lists []bool // open lists: whether each is ordered
	count int    // outermost lists seen
}

func (h *htmlReader) children(n onehtml.Node, f Run, depth int) {
	for c := range n.Children() {
		h.node(c, f, depth+1)
	}
}

// block reads an element that is a paragraph of its own.
func (h *htmlReader) block(n onehtml.Node, f Run, depth int, set func(*Block)) {
	h.flush()
	saved := h.cur
	set(&h.cur)
	h.children(n, f, depth)
	h.flush()
	h.cur = saved
}

func (h *htmlReader) node(n onehtml.Node, f Run, depth int) {
	switch n.Kind() {
	case onehtml.TextNode:
		h.text(n.Data(), f)
		return
	case onehtml.ElementNode:
	default:
		return
	}
	if depth > maxDepth {
		h.drop("content over the nesting limit")
		return
	}
	name := n.Name()
	for a := range n.Attrs() {
		if strings.HasPrefix(a.Name(), "on") {
			h.drop("event handlers")
		}
	}
	if n.Namespace() != onehtml.HTML {
		name = "foreign " + name
	}
	switch name {
	case "p", "div":
		h.block(n, f, depth, func(*Block) {})
	case "h1", "h2", "h3", "h4", "h5", "h6":
		h.block(n, f, depth, func(b *Block) { b.Heading = int(name[1] - '0') })
	case "blockquote":
		h.block(n, f, depth, func(b *Block) { b.Quote = true })
	case "pre":
		f.Code = true
		h.pre++
		h.block(n, f, depth, func(*Block) {})
		h.pre--
	case "ul", "ol":
		h.flush()
		if len(h.lists) == 0 {
			h.count++
		}
		h.lists = append(h.lists, name == "ol")
		saved := h.cur
		h.children(n, f, depth)
		h.flush()
		h.cur = saved
		h.lists = h.lists[:len(h.lists)-1]
	case "li":
		if len(h.lists) == 0 {
			h.block(n, f, depth, func(*Block) {})
			return
		}
		item := &Item{List: h.count - 1, Level: min(len(h.lists)-1, 8), Ordered: h.lists[len(h.lists)-1]}
		h.block(n, f, depth, func(b *Block) { b.List = item })
	case "b", "strong":
		f.Bold = true
		h.children(n, f, depth)
	case "i", "em":
		f.Italic = true
		h.children(n, f, depth)
	case "u", "ins":
		f.Underline = true
		h.children(n, f, depth)
	case "s", "strike", "del":
		f.Strike = true
		h.children(n, f, depth)
	case "code", "kbd", "samp", "tt":
		f.Code = true
		h.children(n, f, depth)
	case "a":
		if a, ok := n.Attribute("href"); ok {
			h.link(&f, a.Value())
		}
		h.children(n, f, depth)
	case "br":
		h.lineBreak(f)
	case "span":
		h.children(n, f, depth)
	case "script", "style", "template", "noscript", "iframe", "object":
		h.drop("the " + name + " element")
	case "img":
		h.drop("images")
	case "table", "tr", "caption":
		h.drop("table structure")
		h.flush()
		h.children(n, f, depth)
		h.flush()
	case "tbody", "thead", "tfoot":
		h.children(n, f, depth)
	case "td", "th":
		h.space = h.started
		h.children(n, f, depth)
	default:
		h.drop("the " + name + " element")
		h.children(n, f, depth)
	}
}
