package spreadsheet

import "strings"

// NamedStyle returns a named cell style as [Styles.NamedStyles] lists them, or
// Normal, and whether there is one of that name.
func (s *Styles) NamedStyle(name string) (Style, bool) {
	if strings.EqualFold(name, "Normal") || name == "" {
		if len(s.named) == 0 {
			return Style{}, true
		}
		return s.style(s.named[0], ""), true
	}
	for i, x := range s.named {
		if strings.EqualFold(s.names[i], name) {
			return s.style(x, s.names[i]), true
		}
	}
	return Style{}, false
}

// Font returns font i of the style sheet, numbered as phonetic properties
// name it, and whether there is one.
func (s *Styles) Font(i int) (Font, bool) {
	if i < 0 || i >= len(s.fonts) {
		return Font{}, false
	}
	return s.fonts[i], true
}
