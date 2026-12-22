package inspect

import (
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

func (s *scanner) show() {
	for _, sl := range s.d.Slides() {
		if v := scrub.Val(s.d.Root(sl.Part), "show"); v == "0" || v == "false" {
			s.add(HiddenSlides, sl.Part, "hidden slide", 1, "", func() []string {
				texts := textsOf(s.d.Root(sl.Part))
				s.d.RemoveSlide(sl)
				return texts
			})
		}
	}
	size := s.d.Root(s.d.Pkg.MainPart()).Child(scrub.NSP, "sldSz")
	cx, cy := number(size, "cx"), number(size, "cy")
	for _, q := range s.d.Parts() {
		root := s.d.Root(q)
		if root.IsZero() || root.NamespaceURI() != scrub.NSP {
			continue
		}
		switch root.LocalName() {
		case "notesMaster", "handoutMaster":
			for _, sp := range shapes(root) {
				if placeholder(sp).IsZero() && strings.TrimSpace(strings.Join(textsOf(sp), "")) != "" {
					s.add(SpeakerNotes, q, "text on a notes or handout master", 1, Unsupported, nil)
				}
			}
		case "sld", "sldLayout", "sldMaster":
			if cx <= 0 || cy <= 0 {
				continue
			}
			for _, sp := range shapes(root) {
				b, ok := s.bounds(q, sp)
				if !ok || b.turned || b.x+b.w > 0 && b.y+b.h > 0 && b.x < cx && b.y < cy {
					continue
				}
				switch {
				case root.LocalName() != "sld":
					s.add(OffSlideContent, q, "shape off a layout or master", 1, Unsupported, nil)
				case animated(root, sp):
					s.add(OffSlideContent, q, "animated shape off the slide", 1, Referenced, nil)
				default:
					s.cut(OffSlideContent, q, "shape off the slide", sp)
				}
			}
		}
	}
}

// shapes returns the top-level shapes of a slide, layout or master, one for
// each set of markup-compatibility alternatives.
func shapes(root markup.Node) []markup.Node {
	var out []markup.Node
	var visit func(markup.Node, int)
	visit = func(n markup.Node, depth int) {
		for c := range n.Elements() {
			switch {
			case isShape(c.LocalName()):
				out = append(out, c)
			case c.NamespaceURI() == scrub.NSMC && depth < 8:
				if c.LocalName() != "Fallback" {
					visit(c, depth+1)
				}
			}
		}
	}
	visit(root.Child(scrub.NSP, "cSld").Child(scrub.NSP, "spTree"), 0)
	return out
}

// placeholder returns the p:ph of a shape.
func placeholder(sp markup.Node) markup.Node {
	for c := range sp.Elements() {
		if ph := c.Child(scrub.NSP, "nvPr").Child(scrub.NSP, "ph"); !ph.IsZero() {
			return ph
		}
	}
	return markup.Node{}
}

func number(n markup.Node, attr string) int64 {
	v, _ := strconv.ParseInt(scrub.Val(n, attr), 10, 64)
	return v
}

type box struct {
	x, y, w, h int64
	turned     bool
}

func ownBounds(sp markup.Node) (box, bool) {
	xfrm := sp.Child(scrub.NSP, "xfrm")
	for _, pr := range []string{"spPr", "grpSpPr"} {
		if x := sp.Child(scrub.NSP, pr).Child(scrub.NSA, "xfrm"); !x.IsZero() {
			xfrm = x
		}
	}
	off, ext := xfrm.Child(scrub.NSA, "off"), xfrm.Child(scrub.NSA, "ext")
	if off.IsZero() || ext.IsZero() {
		return box{}, false
	}
	rot := number(xfrm, "rot")
	return box{number(off, "x"), number(off, "y"), number(ext, "cx"), number(ext, "cy"), rot%21600000 != 0}, true
}

// bounds returns where a shape is, taking a placeholder without a position of
// its own from the layout or master (ECMA-376 Part 1, 19.3.1.36).
func (s *scanner) bounds(q *opc.Part, sp markup.Node) (box, bool) {
	if b, ok := ownBounds(sp); ok {
		return b, true
	}
	ph := placeholder(sp)
	if ph.IsZero() {
		return box{}, false
	}
	for range 2 {
		up := append(s.d.Related(q, "slideLayout"), s.d.Related(q, "slideMaster")...)
		if len(up) == 0 {
			break
		}
		q = up[0]
		for _, other := range shapes(s.d.Root(q)) {
			o := placeholder(other)
			if o.IsZero() || scrub.Val(o, "idx") != scrub.Val(ph, "idx") && scrub.Val(o, "type") != scrub.Val(ph, "type") {
				continue
			}
			if b, ok := ownBounds(other); ok {
				return b, true
			}
		}
	}
	return box{}, false
}
