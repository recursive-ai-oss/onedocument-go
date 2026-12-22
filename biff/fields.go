package biff

import (
	"math"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/codepage"
)

// fields reads the data of a record and of the Continue records after it. A
// read past the end gives zeros and sets bad.
type fields struct {
	b    []byte   // what is left of the current record
	next [][]byte // the records that continue it
	bad  bool
}

func (f *fields) left() int {
	n := len(f.b)
	for _, b := range f.next {
		n += len(b)
	}
	return n
}

// advance moves to the next record when the current one is used up.
func (f *fields) advance() bool {
	for len(f.b) == 0 {
		if len(f.next) == 0 {
			return false
		}
		f.b, f.next = f.next[0], f.next[1:]
	}
	return true
}

// take returns n bytes, which may go on into the following records.
func (f *fields) take(n int) []byte {
	if n >= 0 && n <= len(f.b) {
		out := f.b[:n:n]
		f.b = f.b[n:]
		return out
	}
	if n < 0 || n > f.left() {
		f.bad = true
		f.b, f.next = nil, nil
		return make([]byte, min(max(n, 0), 16))
	}
	out := make([]byte, 0, n)
	for len(out) < n {
		f.advance()
		k := min(n-len(out), len(f.b))
		out = append(out, f.b[:k]...)
		f.b = f.b[k:]
	}
	return out
}

// fixed is take of a small fixed size, always of that length.
func (f *fields) fixed(n int) []byte {
	if b := f.take(n); len(b) == n {
		return b
	}
	return make([]byte, n)
}

func (f *fields) skip(n int) {
	if n > 0 {
		f.take(n)
	}
}

// rest returns everything left.
func (f *fields) rest() []byte { return f.take(f.left()) }

func (f *fields) u8() int      { return int(f.fixed(1)[0]) }
func (f *fields) u16() int     { return int(le.Uint16(f.fixed(2))) }
func (f *fields) i16() int     { return int(int16(le.Uint16(f.fixed(2)))) }
func (f *fields) u32() int     { return int(le.Uint32(f.fixed(4))) }
func (f *fields) f64() float64 { return math.Float64frombits(le.Uint64(f.fixed(8))) }

// chars reads n characters of a BIFF8 string whose first option byte said
// whether they take two bytes. Where the characters go on in a Continue
// record, that record begins with a new option byte ([MS-XLS] 2.5.293).
func (f *fields) chars(n int, wide bool) []uint16 {
	out := make([]uint16, 0, min(n, f.left()))
	for len(out) < n {
		if len(f.b) == 0 {
			if !f.advance() {
				f.bad = true
				break
			}
			wide = f.u8()&1 != 0
			continue
		}
		if !wide {
			k := min(n-len(out), len(f.b))
			for _, c := range f.b[:k] {
				out = append(out, uint16(c))
			}
			f.b = f.b[k:]
		} else {
			if len(f.b) == 1 {
				f.bad = true
				break
			}
			k := min(n-len(out), len(f.b)/2)
			for i := range k {
				out = append(out, le.Uint16(f.b[2*i:]))
			}
			f.b = f.b[2*k:]
		}
	}
	return out
}

// noCch reads a BIFF8 string whose length stood elsewhere: an option byte and
// the characters.
func (f *fields) noCch(n int) string {
	if n <= 0 {
		return ""
	}
	wide := f.u8()&1 != 0
	return string(utf16.Decode(f.chars(n, wide)))
}

// richString is a string with its formatting runs.
type richString struct {
	text     []uint16
	runs     []formatRun
	phonetic bool
}

// formatRun gives the font of the characters from a position on.
type formatRun struct{ at, font int }

func (s richString) String() string { return string(utf16.Decode(s.text)) }

// unicodeString reads an XLUnicodeRichExtendedString ([MS-XLS] 2.5.293).
func (f *fields) unicodeString() richString {
	n := f.u16()
	flags := f.u8()
	runs, extra := 0, 0
	if flags&8 != 0 {
		runs = f.u16()
	}
	if flags&4 != 0 {
		extra = f.u32()
	}
	s := richString{text: f.chars(n, flags&1 != 0), phonetic: flags&4 != 0}
	if runs > f.left()/4 {
		f.bad = true
		runs = f.left() / 4
	}
	for range runs {
		s.runs = append(s.runs, formatRun{f.u16(), f.u16()})
	}
	if extra > 0 {
		if extra > f.left() {
			f.bad = true
			extra = f.left()
		}
		f.skip(extra)
	}
	return s
}

// str reads a string whose length takes size bytes, as the version of the file
// stores strings: Unicode in BIFF8, bytes of the code page before it.
func (b *book) str(f *fields, size int) string {
	var n int
	if size == 1 {
		n = f.u8()
	} else {
		n = f.u16()
	}
	if b.version < 8 {
		return b.decode(f.take(min(n, f.left())))
	}
	flags := f.u8()
	runs, extra := 0, 0
	if flags&8 != 0 {
		runs = f.u16()
	}
	if flags&4 != 0 {
		extra = f.u32()
	}
	s := string(utf16.Decode(f.chars(n, flags&1 != 0)))
	f.skip(min(4*runs+extra, f.left()))
	return s
}

// decode reads bytes in the code page of the file.
func (b *book) decode(p []byte) string {
	return codepage.Decode(b.codepage, p)
}
