package paint

import "recursiveai.org/go/onedocument/layout"

// Room on a page's list is made once for what layout placed there, where it
// would otherwise be copied each time it fills. The counts are estimates: a run
// of text is taken for itself and the two ends of an element around it, and
// what else a page holds makes its own room.

type counts struct{ items, glyphs int }

func (c *counts) line(l *layout.Line) {
	c.items += 3*len(l.Runs) + len(l.Strokes)
	for i := range l.Runs {
		c.glyphs += len(l.Runs[i].Glyphs)
	}
}

// ReserveBlocks makes room on the page added last for the blocks of a canvas.
func (p *Painter) ReserveBlocks(blocks []*layout.Block) {
	var c counts
	for _, b := range blocks {
		c.items += len(b.Fills) + len(b.Strokes)
		if b.Clip != nil && len(b.Lines) == 0 {
			c.items += 2
		}
		for _, l := range b.Lines {
			c.line(l)
		}
	}
	p.reserve(c)
}

// ReserveLines makes room on the page added last for lines of text.
func (p *Painter) ReserveLines(lists ...[]*layout.Line) {
	var c counts
	for _, lines := range lists {
		for _, l := range lines {
			c.line(l)
		}
	}
	p.reserve(c)
}

func (p *Painter) reserve(c counts) {
	if p.list != nil {
		p.list.Grow(c.items, c.glyphs)
	}
}
