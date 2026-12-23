// Package builtinstyle names the cell styles that Excel builds in.
package builtinstyle

import "strconv"

// ECMA-376 Part 1, 18.8.7 (builtinId) and [MS-XLS] 2.5.16 BuiltInStyle number
// them. 12 to 14 are not used.
var names = map[int]string{
	0: "Normal", 3: "Comma", 4: "Currency", 5: "Percent", 6: "Comma [0]", 7: "Currency [0]",
	8: "Hyperlink", 9: "Followed Hyperlink", 10: "Note", 11: "Warning Text", 15: "Title",
	16: "Heading 1", 17: "Heading 2", 18: "Heading 3", 19: "Heading 4", 20: "Input", 21: "Output",
	22: "Calculation", 23: "Check Cell", 24: "Linked Cell", 25: "Total", 26: "Good", 27: "Bad",
	28: "Neutral", 53: "Explanatory Text",
}

// The six accents start here, each as Accent, then 20%, 40% and 60% of it.
const firstAccent, lastAccent = 29, 52

// Name returns the name of built-in style id and whether there is one. level,
// counted from 0, is the outline level of the row and column outline styles
// (ids 1 and 2).
func Name(id, level int) (string, bool) {
	switch {
	case id == 1 || id == 2:
		if level < 0 || level > 6 {
			return "", false
		}
		prefix := "RowLevel_"
		if id == 2 {
			prefix = "ColLevel_"
		}
		return prefix + strconv.Itoa(level+1), true
	case id >= firstAccent && id <= lastAccent:
		accent := "Accent" + strconv.Itoa((id-firstAccent)/4+1)
		if shade := (id - firstAccent) % 4; shade > 0 {
			accent = strconv.Itoa(20*shade) + "% - " + accent
		}
		return accent, true
	}
	name, ok := names[id]
	return name, ok
}
