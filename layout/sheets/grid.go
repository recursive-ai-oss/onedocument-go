package sheets

import (
	"slices"
	"sort"

	"recursiveai.org/go/onedocument/layout"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// pixel is a pixel at 96 to the inch.
const pixel = layout.Point * 3 / 4

// device is a dot of the 600 to the inch that Excel prints at.
const device = layout.Point * 72 / 600

// screen is how Excel measures a sheet: in the pixels of the display, which it
// carries over to the printer in the widest digit of the normal font.
type screen struct {
	dpi   int // pixels to the inch of the display
	digit int // the widest digit of the normal font, in those pixels
	print int // the same digit in device dots
}

// across is the printed width of a number of screen pixels: as many of the
// printer's digits as the pixels are of the screen's. It is not rounded to
// dots: Excel rounds where a column starts, not how wide it is.
func (s screen) across(px int) layout.Length {
	return layout.Length((int64(px)*int64(s.print)*int64(device) + int64(s.digit/2)) / int64(s.digit))
}

// The padding of a cell: two pixels at the left, and two and the gridline at
// the right (ECMA-376 Part 1, 18.3.1.13).
const (
	padLeft  = 2 * pixel
	padRight = 3 * pixel
)

// grid is the columns and rows of one sheet, unscaled. x[c] is the right edge
// of column c and y[r] the foot of row r, with x[0] and y[0] zero.
type grid struct {
	x, y []layout.Length
}

func (g *grid) width(c int) layout.Length  { return g.x[c] - g.x[c-1] }
func (g *grid) height(r int) layout.Length { return g.y[r] - g.y[r-1] }

// widths answers the width of any column of a sheet.
type widths struct {
	s     *spreadsheet.Sheet
	px    screen
	other layout.Length
	cache []layout.Length // -1 where not yet asked
}

// columnPixels is the width of a column that stores width w (ECMA-376 Part 1,
// 18.3.1.13).
func columnPixels(w float64, mdw int) int {
	w = max(0, min(w, 255))
	return int((float64(w*256) + float64(128/mdw)) / 256 * float64(mdw))
}

func newWidths(s *spreadsheet.Sheet, on screen) *widths {
	mdw := on.digit
	format := s.Node().Child(nsMain, "sheetFormatPr")
	var px int
	if w := number(format, "defaultColWidth", 0); w > 0 {
		px = columnPixels(w, mdw)
	} else {
		// The base width, its margins and the gridline, rounded up to eight
		// pixels (18.3.1.81). The margins grow with the digit (18.3.1.13),
		// and Excel takes a base width of 0 for the default of 8.
		base := integer(format, "baseColWidth", 8, 0, 255)
		if base == 0 {
			base = 8
		}
		px = (base*mdw + 2*((mdw+3)/4) + 1 + 7) / 8 * 8
	}
	return &widths{s: s, px: on, other: on.across(px)}
}

func (w *widths) of(c int) layout.Length {
	for len(w.cache) <= c {
		w.cache = append(w.cache, -1)
	}
	if w.cache[c] < 0 {
		column := w.s.Column(c)
		v := w.other
		if stored, ok := column.WidthChars(); ok {
			v = w.px.across(columnPixels(stored, w.px.digit))
		}
		if column.Hidden() {
			v = 0
		}
		w.cache[c] = v
	}
	return w.cache[c]
}

// span is the rows or columns from and to, both included.
type span struct{ from, to int }

// chunks cuts the rows or columns of s into pages. edge holds the running
// sizes; room is what a page holds; a break follows each of breaks; and when
// titles repeat, a page that starts after them holds that much less.
func chunks(edge []layout.Length, s span, room layout.Length, breaks []int, title span, max_ int) []span {
	var out []span
	for from := s.from; from <= s.to && len(out) < max_; {
		have := room
		if title.from > 0 && from > title.to {
			have -= edge[title.to] - edge[title.from-1]
		}
		// The last one that fits, at least the first.
		to := from + sort.Search(s.to-from, func(k int) bool { return edge[from+k+1]-edge[from-1] > have })
		i, _ := slices.BinarySearch(breaks, from)
		if i < len(breaks) && breaks[i] < to {
			to = breaks[i]
		}
		out = append(out, span{from, to})
		from = to + 1
	}
	return out
}

// chunkOf is the index of the chunk that holds i, or -1.
func chunkOf(list []span, i int) int {
	k := sort.Search(len(list), func(k int) bool { return list[k].to >= i })
	if k < len(list) && list[k].from <= i {
		return k
	}
	return -1
}
