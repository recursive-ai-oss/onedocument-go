// Package rtftext turns the bytes, escapes and \u words of RTF into text.
package rtftext

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onehtml/encoding"
)

// CharsetCodePage returns the code page of a \fcharsetN value (RTF 1.9.1,
// "Font Table"). Charset 0 is the Windows Latin code page. The default
// charset (1), the symbol charset (2) and unknown values have none.
func CharsetCodePage(charset int) (int, bool) {
	cp, ok := charsets[charset]
	return cp, ok
}

var charsets = map[int]int{0: 1252, 77: 10000, 78: 10001, 79: 10003, 80: 10008, 81: 10002, 83: 10005, 84: 10004,
	85: 10006, 86: 10081, 87: 10021, 88: 10029, 89: 10007, 128: 932, 129: 949, 130: 1361, 134: 936, 136: 950,
	161: 1253, 162: 1254, 163: 1258, 177: 1255, 178: 1256, 186: 1257, 204: 1251, 222: 874, 238: 1250, 254: 437,
	255: 850}

func label(cp int) string {
	switch {
	case cp >= 1250 && cp <= 1258, cp == 874:
		return "windows-" + strconv.Itoa(cp)
	}
	switch cp {
	case 866:
		return "ibm866"
	case 932:
		return "shift_jis"
	case 936:
		return "gbk"
	case 949:
		return "euc-kr"
	case 950:
		return "big5"
	case 10000:
		return "macintosh"
	case 10007:
		return "x-mac-cyrillic"
	case 28591:
		return "iso-8859-1"
	case 28592:
		return "iso-8859-2"
	case 20866:
		return "koi8-r"
	case 54936:
		return "gb18030"
	}
	return ""
}

// Known reports whether Decode reads the code page.
func Known(cp int) bool { return cp == 65001 || upper[cp] != nil || label(cp) != "" }

// Decode converts bytes of a code page to text. A sequence the code page does
// not have reads as U+FFFD, and so does every byte above 127 of a code page
// that is not known.
func Decode(cp int, b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	if cp == 65001 {
		return strings.ToValidUTF8(string(b), "\uFFFD")
	}
	if t := upper[cp]; t != nil {
		out := make([]byte, 0, len(b)*2)
		for _, c := range b {
			if c < 0x80 {
				out = append(out, c)
			} else {
				out = utf8.AppendRune(out, t[c-0x80])
			}
		}
		return string(out)
	}
	if name := label(cp); name != "" {
		if e, ok := encoding.Lookup(name); ok {
			// The only error is a limit on the offset map, which the unbounded
			// setting rules out.
			if r, err := e.Decode(b, encoding.WithBOMSniffing(false), encoding.WithMaxOffsetRuns(-1)); err == nil {
				return r.Text
			}
		}
	}
	out := make([]byte, 0, len(b))
	for _, c := range b {
		if c < 0x80 {
			out = append(out, c)
		} else {
			out = utf8.AppendRune(out, utf8.RuneError)
		}
	}
	return string(out)
}
