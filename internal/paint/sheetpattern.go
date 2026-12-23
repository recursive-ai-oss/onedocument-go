package paint

import (
	"math"

	"recursiveai.org/go/onerender"

	"recursiveai.org/go/onedocument/layout"
)

// The patterns of a cell's fill (ECMA-376 Part 1, 18.18.55) are named by the
// standard and not pictured in it. Each tile is eight rows of eight pixels at 96
// to the inch, a set bit taking the foreground: the grays cover the share of
// their names, dark stripes are two pixels in four and light ones one.
var sheetPatterns = map[string][8]byte{
	"darkGray":        {0x77, 0xdd, 0x77, 0xdd, 0x77, 0xdd, 0x77, 0xdd},
	"mediumGray":      {0xaa, 0x55, 0xaa, 0x55, 0xaa, 0x55, 0xaa, 0x55},
	"lightGray":       {0x88, 0x22, 0x88, 0x22, 0x88, 0x22, 0x88, 0x22},
	"gray125":         {0x88, 0, 0x22, 0, 0x88, 0, 0x22, 0},
	"gray0625":        {0x80, 0, 0x08, 0, 0x80, 0, 0x08, 0},
	"darkHorizontal":  {0xff, 0xff, 0, 0, 0xff, 0xff, 0, 0},
	"darkVertical":    {0xcc, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc, 0xcc},
	"darkDown":        {0xcc, 0x66, 0x33, 0x99, 0xcc, 0x66, 0x33, 0x99},
	"darkUp":          {0x33, 0x66, 0xcc, 0x99, 0x33, 0x66, 0xcc, 0x99},
	"darkGrid":        {0xcc, 0xcc, 0x33, 0x33, 0xcc, 0xcc, 0x33, 0x33},
	"darkTrellis":     {0xff, 0x66, 0xff, 0x99, 0xff, 0x66, 0xff, 0x99},
	"lightHorizontal": {0xff, 0, 0, 0, 0xff, 0, 0, 0},
	"lightVertical":   {0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88, 0x88},
	"lightDown":       {0x88, 0x44, 0x22, 0x11, 0x88, 0x44, 0x22, 0x11},
	"lightUp":         {0x11, 0x22, 0x44, 0x88, 0x11, 0x22, 0x44, 0x88},
	"lightGrid":       {0xff, 0x88, 0x88, 0x88, 0xff, 0x88, 0x88, 0x88},
	"lightTrellis":    {0x99, 0x66, 0x66, 0x99, 0x99, 0x66, 0x66, 0x99},
}

// maxPatternRects bounds the rectangles that cell patterns add to one page;
// past it a pattern is painted as a repeated picture.
const maxPatternRects = 1 << 17

// SheetPattern fills r with a cell pattern in two colours written RRGGBB, as
// rectangles. The tiles are laid from the corner of the page, so that the
// pattern runs on from cell to cell. It reports false, painting nothing, for a
// name that is no pattern.
func (p *Painter) SheetPattern(r layout.Rect, name, foreground, background string) bool {
	rows, ok := sheetPatterns[name]
	if !ok || p.list == nil {
		return ok
	}
	q := pxRect(r)
	if !(q.W > 0 && q.H > 0) {
		return true
	}
	// No tile takes more than 32 rectangles.
	if tiles := (math.Ceil(q.W/8) + 1) * (math.Ceil(q.H/8) + 1); !(tiles*32 <= float64(p.patternRects)) {
		p.tile(rectPath(q.X, q.Y, q.W, q.H), onerender.FillNonZero, rows, hexColor(foreground), hexColor(background))
		return true
	}
	p.FillRect(r, background)
	marks := patternPath(rows, q.X, q.Y, q.X+q.W, q.Y+q.H)
	p.patternRects -= len(marks.Verbs) / 5
	p.fillPath(marks, onerender.FillNonZero, solid(hexColor(foreground)))
	return true
}

// patternPath is the foreground of a tiled pattern within a box: rows and
// columns that are all set are long rectangles, and what is left is taken tile
// by tile.
func patternPath(rows [8]byte, left, top, right, bottom float64) onerender.Path {
	var out path
	add := func(x0, y0, x1, y1 float64) {
		x0, y0, x1, y1 = max(x0, left), max(y0, top), min(x1, right), min(y1, bottom)
		if x1 > x0 && y1 > y0 {
			out.rect(x0, y0, x1-x0, y1-y0)
		}
	}
	// runs calls f for each run of set bits, from the left.
	runs := func(bits byte, f func(from, to float64)) {
		for x := 0; x < 8; x++ {
			if bits&(0x80>>x) == 0 {
				continue
			}
			start := x
			for x < 8 && bits&(0x80>>x) != 0 {
				x++
			}
			f(float64(start), float64(x))
		}
	}
	columns := byte(0xff)
	for _, r := range rows {
		columns &= r
	}
	firstX, firstY := math.Floor(left/8)*8, math.Floor(top/8)*8
	for x := firstX; x < right; x += 8 {
		runs(columns, func(from, to float64) { add(x+from, top, x+to, bottom) })
	}
	for y := firstY; y < bottom; y += 8 {
		for i, j := 0, 1; i < 8; i, j = j, j+1 {
			// Rows alike one above the other are one rectangle.
			for j < 8 && rows[j] == rows[i] {
				j++
			}
			y0, y1 := y+float64(i), y+float64(j)
			if rows[i] == 0xff {
				add(left, y0, right, y1)
			} else if rest := rows[i] &^ columns; rest != 0 {
				for x := firstX; x < right; x += 8 {
					runs(rest, func(from, to float64) { add(x+from, y0, x+to, y1) })
				}
			}
		}
	}
	return out.Path
}
