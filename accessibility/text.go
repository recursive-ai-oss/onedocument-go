package accessibility

import (
	"math"
	"strings"
	"unicode"
)

// ContrastRatio returns the contrast of two sRGB colours, each 0xRRGGBB, from 1
// to 21 as WCAG 2.1 defines it from their relative luminances.
func ContrastRatio(foreground, background uint32) float64 {
	a, b := luminance(foreground), luminance(background)
	return (math.Max(a, b) + 0.05) / (math.Min(a, b) + 0.05)
}

// ContrastPasses reports whether a ratio is enough for text of a size in points
// (WCAG 2.1, success criterion 1.4.3): 4.5 to 1, or 3 to 1 for large text,
// which is 18 points, or 14 points and bold.
func ContrastPasses(ratio, points float64, bold bool) bool {
	if points >= 18 || bold && points >= 14 {
		return ratio >= 3
	}
	return ratio >= 4.5
}

func luminance(rgb uint32) float64 {
	channel := func(v uint32) float64 {
		c := float64(v&0xFF) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return float64(0.2126*channel(rgb>>16)) + float64(0.7152*channel(rgb>>8)) + float64(0.0722*channel(rgb))
}

// blend returns fg at opacity alpha (0 to 255) over bg.
func blend(fg, bg uint32, alpha uint8) uint32 {
	var out uint32
	for shift := 0; shift <= 16; shift += 8 {
		f, b := fg>>shift&0xFF, bg>>shift&0xFF
		out |= (f*uint32(alpha) + b*(255-uint32(alpha)) + 127) / 255 << shift
	}
	return out
}

// altTextRules judges the alternative text of an object that needs it.
func (c *checker) altTextRules(at Location, object, descr, title string, suggested bool, fixes []fixer) {
	text := strings.TrimSpace(descr)
	if text == "" {
		text = strings.TrimSpace(title)
	}
	switch {
	case text == "":
		c.add(AltTextMissing, at, object, "the object has no alternative text", fixes...)
		return
	case looksLikeFile(text):
		c.add(AltTextFileName, at, object, "the alternative text is a file name", fixes...)
	}
	if suggested && strings.Contains(text, "Description automatically generated") {
		c.add(AltTextSuggested, at, object, "the alternative text was generated and should be reviewed", fixes...)
	}
}

// looksLikeFile reports a path, or a name ending in a dot and 1 to 5 letters or
// digits of which one at least is a letter.
func looksLikeFile(s string) bool {
	if strings.ContainsAny(s, "\n\r") {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, `\\`) ||
		len(s) > 2 && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	dot := strings.LastIndexByte(s, '.')
	if dot <= 0 || unicode.IsSpace(rune(s[dot-1])) {
		return false
	}
	ext := s[dot+1:]
	if len(ext) < 1 || len(ext) > 5 {
		return false
	}
	letter := false
	for _, r := range ext {
		switch {
		case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
			letter = true
		case r < '0' || r > '9':
			return false
		}
	}
	return letter
}

// vagueLink reports link text that does not say where the link goes.
func vagueLink(text, address string) bool {
	t := strings.ToLower(strings.Join(strings.Fields(text), " "))
	t = strings.TrimRight(t, ".!:…>» ")
	switch t {
	case "", "click here", "here", "read more":
		return true
	}
	if strings.HasPrefix(t, "http://") || strings.HasPrefix(t, "https://") || strings.HasPrefix(t, "www.") {
		return !strings.Contains(t, " ")
	}
	a := strings.TrimRight(strings.ToLower(address), "/")
	t = strings.TrimRight(t, "/")
	return a != "" && (t == a || t == strings.TrimPrefix(a, "mailto:"))
}

// normalTitle is a title with case and spacing set aside.
func normalTitle(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// defaultName reports a name that is one of the words followed by digits.
func defaultName(name string, words ...string) bool {
	for _, w := range words {
		rest, ok := strings.CutPrefix(name, w)
		if ok && rest != "" && strings.Trim(rest, "0123456789") == "" {
			return true
		}
	}
	return false
}
