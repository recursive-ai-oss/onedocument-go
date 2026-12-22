package codepage

import (
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

// Code pages that are not single-byte Windows pages.
const (
	UTF16    = 1200
	ASCII    = 20127
	Latin1   = 28591
	UTF8     = 65001
	MacRoman = 10000
)

func init() { high[MacRoman] = &macRoman }

// Supported reports whether [Text] and [Encode] know the code page: the
// Windows pages 874, 932, 936, 949, 950 and 1250 to 1258, Mac Roman, ASCII,
// ISO 8859-1, UTF-8 and UTF-16.
func Supported(page int) bool {
	switch page {
	case UTF16, UTF8, ASCII, Latin1:
		return true
	}
	return high[page] != nil || double[page] != nil
}

// Text returns the text of b in the code page. A page that is not supported is
// read as 1252, and a byte or byte pair that stands for nothing as U+FFFD.
func Text(page int, b []byte) string {
	switch page {
	case UTF8:
		return strings.ToValidUTF8(string(b), "\uFFFD")
	case UTF16:
		u := make([]uint16, len(b)/2)
		for i := range u {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		return string(utf16.Decode(u))
	}
	var out strings.Builder
	out.Grow(len(b))
	if d := double[page]; d != nil {
		d.load()
		for i := 0; i < len(b); i++ {
			c := b[i]
			if row := d.rows[c]; row != nil && i+1 < len(b) && b[i+1] >= firstTrail {
				out.WriteRune(rune(row[b[i+1]-firstTrail]))
				i++
				continue
			}
			out.WriteRune(d.single[c])
		}
		return out.String()
	}
	for _, c := range b {
		switch {
		case page == Latin1:
			out.WriteRune(rune(c))
		case page == ASCII && c >= 0x80:
			out.WriteRune(utf8.RuneError)
		default:
			out.WriteRune(Rune(page, c))
		}
	}
	return out.String()
}

// Encode returns s in the code page, with "?" for a character the page does
// not hold. A page that is not supported is written as 1252.
func Encode(page int, s string) []byte {
	switch page {
	case UTF8:
		return []byte(strings.ToValidUTF8(s, "\uFFFD"))
	case UTF16:
		u := utf16.Encode([]rune(s))
		out := make([]byte, 0, 2*len(u))
		for _, c := range u {
			out = append(out, byte(c), byte(c>>8))
		}
		return out
	}
	if !Supported(page) {
		page = 1252
	}
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r < 0x80:
			out = append(out, byte(r))
		case page == Latin1 && r < 0x100:
			out = append(out, byte(r))
		case page == ASCII || page == Latin1 || r == utf8.RuneError:
			out = append(out, '?')
		default:
			if c, ok := reverse(page)[r]; !ok {
				out = append(out, '?')
			} else if c > 0xFF {
				out = append(out, byte(c>>8), byte(c))
			} else {
				out = append(out, byte(c))
			}
		}
	}
	return out
}

var reversed sync.Map // of page to map[rune]uint16

// reverse maps the characters of a page to their bytes; the lowest code wins.
func reverse(page int) map[rune]uint16 {
	if m, ok := reversed.Load(page); ok {
		return m.(map[rune]uint16)
	}
	m := map[rune]uint16{}
	add := func(r rune, code int) {
		if _, ok := m[r]; !ok && r != utf8.RuneError {
			m[r] = uint16(code)
		}
	}
	if d := double[page]; d != nil {
		d.load()
		for c := 0x80; c < 0x100; c++ {
			if d.rows[c] == nil {
				add(d.single[c], c)
			}
		}
		for lead, row := range d.rows {
			if row == nil {
				continue
			}
			for i, r := range row {
				add(rune(r), lead<<8|(i+firstTrail))
			}
		}
	} else {
		for c := 0x80; c < 0x100; c++ {
			add(Rune(page, byte(c)), c)
		}
	}
	v, _ := reversed.LoadOrStore(page, m)
	return v.(map[rune]uint16)
}

const firstTrail = 0x40

// dbcs is a double-byte code page: its single bytes, and a row of characters
// for each lead byte, one for each trail byte from 0x40.
type dbcs struct {
	singles, leads, pairs string
	once                  sync.Once
	single                [256]rune
	rows                  [256]*[256 - firstTrail]uint16
}

func (d *dbcs) load() {
	d.once.Do(func() {
		for i := range 128 {
			d.single[i] = rune(i)
		}
		i := 128
		for _, r := range d.singles {
			d.single[i] = r
			i++
		}
		rows := make([][256 - firstTrail]uint16, len(d.leads))
		i = 0
		for _, r := range d.pairs {
			rows[i/(256-firstTrail)][i%(256-firstTrail)] = uint16(r)
			i++
		}
		for i := range len(d.leads) {
			d.rows[d.leads[i]] = &rows[i]
		}
	})
}
