package scrub

import (
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Slide is one entry of a presentation's slide list.
type Slide struct {
	Node markup.Node
	Rel  string // the relationship id
	Part *opc.Part
}

// Slides lists the slides in show order.
func (d *Doc) Slides() []Slide {
	m := d.Pkg.MainPart()
	var out []Slide
	for _, n := range Find(d.Root(m).Child(NSP, "sldIdLst"), NSP, "sldId") {
		id, _ := n.Attr(NSR, "id")
		if q := d.Target(m, id); q != nil {
			out = append(out, Slide{n, id, q})
		}
	}
	return out
}

// RemoveSlide takes a slide out of the show, with the entries of sections and
// custom shows and the links that lead to it. It returns how many links of
// other parts it removed.
func (d *Doc) RemoveSlide(s Slide) (links int) {
	m := d.Pkg.MainPart()
	if !Attached(s.Node) {
		return 0
	}
	number := Val(s.Node, "id")
	d.DropRel(m, s.Rel)
	for _, e := range Elements(d.Root(m)) {
		switch {
		case e.LocalName() == "sldId" && e.NamespaceURI() != NSP && Val(e, "id") == number:
			Cut(e) // a section's entry
		case e.Is(NSP, "custShow") && e.Child(NSP, "sldLst").FirstElement().IsZero():
			Cut(e)
		}
	}
	for _, q := range d.Parts() {
		rels := d.Rels(q)
		if q == m || q == s.Part || rels == nil {
			continue
		}
		var ids []string
		for r := range rels.All() {
			if !r.External && rels.Part(r) == s.Part {
				ids = append(ids, r.ID)
			}
		}
		for _, id := range ids {
			if q.ContentType() == slideType {
				links++
			}
			d.DropRel(q, id)
		}
	}
	d.DropTitles()
	return links
}

const slideType = "application/vnd.openxmlformats-officedocument.presentationml.slide+xml"
