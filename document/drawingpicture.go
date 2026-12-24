package document

import (
	"iter"

	"recursiveai.org/go/onedocument/internal/dmlpicture"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// DrawingPicture is one picture of a [Drawing].
type DrawingPicture struct {
	// Width and Height are the size shown, in a group after the group's scale;
	// 0 where the file states none.
	Width, Height EMU
	// Description is the alternative text: that of the drawing, or in a group
	// that of the picture itself.
	Description string
	// Crop is what is cut off the left, top, right and bottom of the picture,
	// in thousandths of a percent: 50000 is half.
	Crop [4]int

	part *opc.Part
	blip markup.Node
}

// Pictures iterates over the pictures of the drawing: its one picture, or every
// picture of its group or canvas, in order. Pictures inside text boxes belong
// to the boxes and are not included. [Drawing.Image] gives the first only.
func (g Drawing) Pictures() iter.Seq[DrawingPicture] {
	return func(yield func(DrawingPicture) bool) {
		if content := dmlpicture.Read(g.node); content.Grouped {
			for _, p := range content.Pictures {
				if !yield(DrawingPicture{Width: EMU(p.Width), Height: EMU(p.Height), Description: p.Description,
					Crop: p.Crop, part: g.part, blip: p.Blip}) {
					return
				}
			}
			return
		}
		blip := g.blip()
		if blip.IsZero() {
			return
		}
		p := DrawingPicture{Width: g.Width, Height: g.Height, Description: g.Description, part: g.part, blip: blip}
		if rect := blip.Parent().Child(nsA, "srcRect"); !rect.IsZero() {
			for i, side := range [4]string{"l", "t", "r", "b"} {
				v, _ := rect.Attr("", side)
				p.Crop[i] = int(max(-100_000, min(emuText(v), 100_000)))
			}
		}
		yield(p)
	}
}

// ImageID returns the relationship id of the picture. linked reports a picture
// that is referenced, not stored; it is never fetched.
func (p DrawingPicture) ImageID() (id string, linked bool) {
	if id, ok := p.blip.Attr(nsR, "embed"); ok {
		return id, false
	}
	id, ok := p.blip.Attr(nsR, "link")
	return id, ok
}

// Image returns the part holding the picture, or nil.
func (p DrawingPicture) Image() *opc.Part {
	id, linked := p.ImageID()
	return imagePart(p.part, id, linked)
}
