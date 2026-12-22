package layout

import "recursiveai.org/go/onedocument/document"

// Piece is a run of the blocks of a body whose first lines are on one group of
// pages.
type Piece struct {
	// Page is the number of the page the piece starts on.
	Page int
	// Blocks are the paragraphs and tables of the piece, in order.
	Blocks []document.Block
}

type blockStart struct {
	block document.Block
	page  int // from 0
}

// Pieces splits the body where each group of pages begins. A piece starts with
// a block: one that runs over a page boundary belongs to the piece it starts
// in, and a group of pages that no block starts on gives no piece. A block that
// shows nothing stays with the one before it. pagesPerPiece below 1 is 1.
func (r *Result) Pieces(pagesPerPiece int) []Piece {
	n := max(1, pagesPerPiece)
	var out []Piece
	group := -1
	for _, s := range r.starts {
		if g := s.page / n; g > group {
			group = g
			out = append(out, Piece{Page: s.page + 1})
		}
		p := &out[len(out)-1]
		p.Blocks = append(p.Blocks, s.block)
	}
	return out
}

// blockStarts records the page each block of the body starts on.
func blockStarts(parts [][]document.Block, m *pageMap) []blockStart {
	var out []blockStart
	page := 0
	for _, part := range parts {
		for _, bl := range part {
			found := false
			paragraphs([]document.Block{bl}, func(p document.Paragraph, _ bool) {
				if i, ok := m.paras[p.Node()]; ok && !found {
					page, found = max(page, i), true
				}
			})
			out = append(out, blockStart{bl, page})
		}
	}
	return out
}
