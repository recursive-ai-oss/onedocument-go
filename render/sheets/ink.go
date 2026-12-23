package sheets

import (
	"recursiveai.org/go/onefont"

	"recursiveai.org/go/onedocument/layout"
)

// The clip of a cell's text is what cuts off text that is too large for it.
// Around text that lies inside anyway it changes nothing and costs a state of
// the graphics in every file, so it is left out where that is certain.

// inkMargin is how far inside its clip everything has to lie: a pixel, for the
// pictures whose edges are smoothed.
const inkMargin = layout.Point * 3 / 4

type glyphKey struct {
	face *onefont.Face
	id   onefont.GlyphID
}

type glyphBox struct {
	bounds onefont.Rect
	known  bool
}

// colorTables are those of fonts whose glyphs are drawn beyond their outlines.
var colorTables = []onefont.Tag{onefont.MakeTag("COLR"), onefont.MakeTag("CBDT"), onefont.MakeTag("sbix"), onefont.MakeTag("SVG ")}

func (b *builder) glyph(face *onefont.Face, id onefont.GlyphID) glyphBox {
	key := glyphKey{face, id}
	if box, ok := b.boxes[key]; ok {
		return box
	}
	bounds, _, err := face.GlyphBounds(id)
	box := glyphBox{bounds, err == nil}
	for _, t := range colorTables {
		box.known = box.known && !face.HasTable(t)
	}
	b.boxes[key] = box
	return box
}

// within tells that all a block of a cell draws lies inside r.
func (b *builder) within(block *layout.Block, r layout.Rect) bool {
	if len(block.Turns) > 0 || len(block.Strokes) > 0 {
		return false
	}
	left, top := r.X+inkMargin, r.Y+inkMargin
	right, bottom := r.X+r.Width-inkMargin, r.Y+r.Height-inkMargin
	for _, f := range block.Fills {
		if f.Rect.X < left || f.Rect.Y < top || f.Rect.X+f.Rect.Width > right || f.Rect.Y+f.Rect.Height > bottom {
			return false
		}
	}
	for _, l := range block.Lines {
		if len(l.Strokes) > 0 {
			return false
		}
		for i := range l.Runs {
			run := &l.Runs[i]
			if run.Kind != layout.TextRun || run.Leader != "" || run.Face == nil ||
				run.Style != nil && run.Style.Scale != 0 && run.Style.Scale != 100 {
				return false
			}
			unit := float64(run.Size) / float64(max(run.Face.UnitsPerEm(), 1))
			for _, g := range run.Glyphs {
				box := b.glyph(run.Face, g.ID)
				if !box.known {
					return false
				}
				if box.bounds.Empty() {
					// Only a space is known to show nothing without an outline.
					if g.Cluster < 0 || g.Cluster >= len(run.Text) || run.Text[g.Cluster] != ' ' {
						return false
					}
					continue
				}
				x, y := run.X+g.X, l.Baseline-run.Raise-g.Y
				if x+layout.Length(float64(box.bounds.MinX)*unit) < left || x+layout.Length(float64(box.bounds.MaxX)*unit) > right ||
					y-layout.Length(float64(box.bounds.MaxY)*unit) < top || y-layout.Length(float64(box.bounds.MinY)*unit) > bottom {
					return false
				}
			}
		}
	}
	return true
}

// text paints the block of a cell's text.
func (b *builder) text(block *layout.Block) {
	if block.Clip != nil && b.within(block, *block.Clip) {
		free := *block
		free.Clip = nil
		block = &free
	}
	b.p.Block(block)
}
