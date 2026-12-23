package presentation

import (
	"strings"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Commit puts the edits made so far into the parts of the package, so that
// [Presentation.Package] shows them: [opc.Part.Data] and
// [opc.Package.WriteFlatTo] otherwise return a part as it was last read or
// written. Writing and saving commit by themselves. Parts that were not edited
// stay as they were, and committing twice changes nothing.
func (p *Presentation) Commit() error {
	p.flush()
	return nil
}

// Reference is a relationship that the markup of a shape names.
type Reference struct {
	// ID is the id the markup gives, and Type the type of the relationship.
	ID, Type string
	// Part is what an internal relationship leads to; nil for an external one
	// or one whose part is not in the package.
	Part *opc.Part
	// Target is the target as the relationship states it: for an external one,
	// the address, which is never followed.
	Target   string
	External bool
}

// References lists the relationships that the markup of the shape and of what
// it holds names, in document order: pictures, charts, diagrams, media, links
// and embedded objects (ECMA-376 Part 1, 22.8). An id that names no
// relationship is left out; one named twice is listed twice. The error is that
// of reading the relationships of the part.
func (s *Shape) References() ([]Reference, error) {
	rels, err := s.surface.part.Relationships()
	if err != nil {
		return nil, err
	}
	var out []Reference
	visit := func(n markup.Node) {
		for a := range n.Attrs() {
			if markup.Canonical(a.Name.Space) != nsR || a.Value == "" {
				continue
			}
			if rel, ok := rels.ByID(a.Value); ok {
				r := Reference{ID: rel.ID, Type: rel.Type, Target: rel.Target, External: rel.External}
				if !rel.External {
					r.Part = rels.Part(rel)
				}
				out = append(out, r)
			}
		}
	}
	visit(s.node)
	for n := range s.node.Descendants() {
		visit(n)
	}
	return out, nil
}

// Insertion reports what [Presentation.InsertSlides] added.
type Insertion struct {
	// Slides are the new slides, in order.
	Slides []*Slide
	// Masters, Layouts and Images count the parts that came along: none when
	// the slides are of this presentation or use what is already there.
	Masters, Layouts, Images int
}

// carried counts the masters, layouts and images of the package.
func (p *Presentation) carried() Insertion {
	var n Insertion
	for part := range p.pkg.Parts() {
		switch t := part.ContentType(); {
		case t == ctMaster:
			n.Masters++
		case t == ctLayout:
			n.Layouts++
		case strings.HasPrefix(t, "image/"):
			n.Images++
		}
	}
	return n
}
