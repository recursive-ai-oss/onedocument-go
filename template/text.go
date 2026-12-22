package template

import (
	"io"
	"strings"
)

// textBinder binds plain text: a unit for each line.
type textBinder struct{ root *node }

func (b textBinder) stories() []*node { return []*node{b.root} }

func (b textBinder) span(_ string, first, last *node) (span, bool) {
	if first == last {
		return span{inline: true}, true
	}
	return span{parent: b.root, first: first.index, last: last.index}, true
}

func (b textBinder) render(r *run, w io.Writer) error {
	var lines []string
	for _, o := range r.renderRange(b.root, b.root.lo, b.root.hi, nil) {
		var line strings.Builder
		for _, p := range o.pieces {
			switch p.kind {
			case pieceText, pieceLink:
				line.WriteString(p.text)
			case pieceBreak:
				line.WriteByte('\n')
			}
		}
		lines = append(lines, line.String())
	}
	_, err := io.WriteString(w, strings.Join(lines, "\n"))
	return err
}
