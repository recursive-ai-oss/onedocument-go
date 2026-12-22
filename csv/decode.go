package csv

import (
	"bytes"
	"io"
	"unicode/utf16"
	"unicode/utf8"
)

// windows1252 maps the bytes 0x80 to 0x9F (the WHATWG Encoding Standard's
// index windows-1252); every other byte is the code point of the same value.
var windows1252 = [32]rune{
	0x20AC, 0x81, 0x201A, 0x192, 0x201E, 0x2026, 0x2020, 0x2021, 0x2C6, 0x2030, 0x160, 0x2039, 0x152, 0x8D, 0x17D, 0x8F,
	0x90, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x2DC, 0x2122, 0x161, 0x203A, 0x153, 0x9D, 0x17E, 0x178,
}

const chunk = 32 << 10

// decoder turns input of a known encoding into UTF-8.
type decoder struct {
	src     io.Reader
	enc     Encoding
	in      []byte // input not yet decoded
	out     []byte // decoded and not yet read
	buf     []byte
	err     error
	invalid bool // something had no meaning in the encoding
}

func (d *decoder) Read(p []byte) (int, error) {
	for len(d.out) == 0 {
		if d.err != nil {
			return 0, d.err
		}
		have := copy(d.buf, d.in)
		n, err := d.src.Read(d.buf[have:])
		d.err = err
		d.in = d.buf[:have+n]
		d.decode(err != nil)
	}
	n := copy(p, d.out)
	d.out = d.out[n:]
	return n, nil
}

func (d *decoder) bad(out []byte) []byte {
	d.invalid = true
	return utf8.AppendRune(out, utf8.RuneError)
}

// decode moves what it can of in to out; at the end of the input, everything.
func (d *decoder) decode(final bool) {
	out := d.out[:0]
	in := d.in
	switch d.enc {
	case UTF16LE, UTF16BE:
		unit := func(i int) rune {
			if d.enc == UTF16LE {
				return rune(in[i]) | rune(in[i+1])<<8
			}
			return rune(in[i])<<8 | rune(in[i+1])
		}
		i := 0
		for i+1 < len(in) {
			r := unit(i)
			if utf16.IsSurrogate(r) {
				if i+3 >= len(in) && !final {
					break
				}
				if i+3 < len(in) {
					if c := utf16.DecodeRune(r, unit(i+2)); c != utf8.RuneError {
						out = utf8.AppendRune(out, c)
						i += 4
						continue
					}
				}
				out = d.bad(out)
			} else {
				out = utf8.AppendRune(out, r)
			}
			i += 2
		}
		in = in[i:]
		if final && len(in) > 0 {
			out, in = d.bad(out), nil
		}
	case Windows1252, ISO88591, ASCII:
		for _, b := range in {
			switch {
			case b < 0x80:
				out = append(out, b)
			case d.enc == ASCII:
				out = d.bad(out)
			case b < 0xA0 && d.enc == Windows1252:
				out = utf8.AppendRune(out, windows1252[b-0x80])
			default:
				out = utf8.AppendRune(out, rune(b))
			}
		}
		in = nil
	default:
		if utf8.Valid(in) {
			out, in = append(out, in...), nil
			break
		}
		i := 0
		for i < len(in) {
			r, size := utf8.DecodeRune(in[i:])
			if r == utf8.RuneError && size == 1 {
				if !final && !utf8.FullRune(in[i:]) {
					break
				}
				out = d.bad(out)
			} else {
				out = append(out, in[i:i+size]...)
			}
			i += size
		}
		in = in[i:]
	}
	d.in, d.out = in, out
}

// validUTF8 reads r to its end and reports whether all of it is UTF-8.
func validUTF8(r io.Reader) (bool, error) {
	buf := make([]byte, chunk)
	have := 0
	for {
		n, err := r.Read(buf[have:])
		n += have
		// A character cut off by the end of the block waits for the next one.
		cut := n
		for i := n - 1; i >= 0 && i >= n-utf8.UTFMax; i-- {
			if utf8.RuneStart(buf[i]) {
				if !utf8.FullRune(buf[i:n]) {
					cut = i
				}
				break
			}
		}
		if !utf8.Valid(buf[:cut]) {
			return false, nil
		}
		have = copy(buf, buf[cut:n])
		if err == io.EOF {
			return have == 0, nil
		}
		if err != nil {
			return false, err
		}
	}
}

// open looks at the start of src and returns a reader of its text as UTF-8.
// assumed reports that the encoding was taken to be Windows-1252.
func open(src io.Reader, given Encoding) (d *decoder, assumed bool, err error) {
	seeker, seekable := src.(io.ReadSeeker)
	var at int64
	if seekable {
		at, err = seeker.Seek(0, io.SeekCurrent)
		seekable = err == nil
	}
	head := make([]byte, chunk)
	n, err := io.ReadFull(src, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, false, err
	}
	ended := err != nil
	head = head[:n]
	enc := given
	switch {
	case bytes.HasPrefix(head, []byte{0xEF, 0xBB, 0xBF}):
		enc, head = UTF8, head[3:]
	case bytes.HasPrefix(head, []byte{0xFF, 0xFE}):
		enc, head = UTF16LE, head[2:]
	case bytes.HasPrefix(head, []byte{0xFE, 0xFF}):
		enc, head = UTF16BE, head[2:]
	case enc == AutoEncoding:
		valid := false
		switch {
		case ended:
			valid = utf8.Valid(head)
		case seekable:
			if _, err = seeker.Seek(at, io.SeekStart); err != nil {
				return nil, false, err
			}
			if valid, err = validUTF8(seeker); err != nil {
				return nil, false, err
			}
			if _, err = seeker.Seek(at+int64(n), io.SeekStart); err != nil {
				return nil, false, err
			}
		default:
			// Only the first block can be judged.
			end := len(head)
			for i := end - 1; i >= 0 && i >= end-utf8.UTFMax; i-- {
				if utf8.RuneStart(head[i]) {
					if !utf8.FullRune(head[i:]) {
						end = i
					}
					break
				}
			}
			valid = utf8.Valid(head[:end])
		}
		enc = UTF8
		if !valid {
			enc, assumed = Windows1252, true
		}
	}
	rest := io.MultiReader(bytes.NewReader(head), src)
	return &decoder{src: rest, enc: enc, buf: make([]byte, chunk)}, assumed, nil
}
