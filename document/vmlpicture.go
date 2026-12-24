package document

import (
	"iter"

	"recursiveai.org/go/onedocument/internal/vmlshape"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// VMLPicture is the picture held by a VML shape (v:imagedata), the form of
// older documents and of the preview of an embedded object.
type VMLPicture struct {
	// Width and Height are the size shown; 0 where the shape states none.
	Width, Height EMU
	// Description is the alternative text of the shape, else the title of the
	// picture.
	Description string
	// Floating reports a shape placed on the page rather than set in the line.
	Floating bool
	// Crop is what is cut off the left, top, right and bottom of the picture,
	// in thousandths of a percent: 50000 is half.
	Crop [4]int

	part *opc.Part
	data markup.Node
}

// VMLPictures iterates over the pictures of a VMLItem: those of its shapes and
// of the shapes of its groups, in order, but not those inside text boxes. Other
// items have none.
func (i Item) VMLPictures() iter.Seq[VMLPicture] {
	return func(yield func(VMLPicture) bool) {
		if i.Kind != VMLItem {
			return
		}
		for _, p := range vmlshape.Read(i.node).Pictures {
			if !yield(VMLPicture{Width: EMU(p.Width), Height: EMU(p.Height), Description: p.Description,
				Floating: p.Floating, Crop: p.Crop, part: i.part, data: p.Data}) {
				return
			}
		}
	}
}

// ImageID returns the relationship id of the stored picture. linked reports a
// picture that is only referenced, which is never fetched; its id is then "" if
// the shape names it by address and not by a relationship.
func (p VMLPicture) ImageID() (id string, linked bool) {
	id, ok := p.data.Attr(nsR, "id")
	if !ok {
		id, ok = p.data.Attr("urn:schemas-microsoft-com:office:office", "relid")
	}
	if !ok {
		_, byRelation := p.data.Attr(nsR, "href")
		_, byAddress := p.data.Attr("urn:schemas-microsoft-com:office:office", "href")
		return "", byRelation || byAddress
	}
	if rels, err := p.part.Relationships(); err == nil {
		if rel, found := rels.ByID(id); found && rel.External {
			return id, true
		}
	}
	return id, false
}

// Image returns the part holding the picture, or nil.
func (p VMLPicture) Image() *opc.Part {
	id, linked := p.ImageID()
	if id == "" || linked {
		return nil
	}
	rels, err := p.part.Relationships()
	if err != nil {
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok {
		return nil
	}
	return rels.Part(rel)
}
