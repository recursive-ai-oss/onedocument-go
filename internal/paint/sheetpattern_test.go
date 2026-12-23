package paint

import "testing"

// TestPatternPath checks that the rectangles of each pattern cover the pixels
// its tile sets, and no others, in a box that cuts tiles at every side.
func TestPatternPath(t *testing.T) {
	if len(sheetPatterns) != 17 {
		t.Fatalf("%d patterns; ST_PatternType has 17 besides none and solid", len(sheetPatterns))
	}
	for name, rows := range sheetPatterns {
		const left, top, right, bottom = 3, 5, 29, 27
		q := patternPath(rows, left, top, right, bottom)
		for y := range 32 {
			for x := range 32 {
				cx, cy, covered := float64(x)+0.5, float64(y)+0.5, false
				// Each rectangle is a move, three lines and a close.
				for i := 0; i+8 <= len(q.Coords); i += 8 {
					covered = covered || cx > q.Coords[i] && cx < q.Coords[i+2] && cy > q.Coords[i+1] && cy < q.Coords[i+5]
				}
				want := x >= left && x < right && y >= top && y < bottom && rows[y%8]&(0x80>>(x%8)) != 0
				if covered != want {
					t.Fatalf("%s: pixel %d,%d covered %v", name, x, y, covered)
				}
			}
		}
	}
}
