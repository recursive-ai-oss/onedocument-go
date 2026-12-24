// Package limits applies the resource limits of package diag.
package limits

import (
	"io"
	"slices"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
)

// Exceeded returns the error for the limit with the given field name.
func Exceeded(name string, max int64, loc diag.Location) error {
	return &diag.LimitError{Limit: name, Max: max, Location: loc}
}

// ReadAll is io.ReadAll bounded by MaxPartSize: the input is never buffered
// beyond the limit.
func ReadAll(r io.Reader, lim diag.Limits, loc diag.Location) ([]byte, error) {
	max := lim.WithDefaults().MaxPartSize
	buf := make([]byte, 0, 4096)
	for {
		if len(buf) == cap(buf) {
			buf = slices.Grow(buf, len(buf))
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > max {
			return nil, Exceeded("MaxPartSize", max, loc)
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// Covered is how many cells the ranges of array formulas and data tables of a
// workbook may cover, in a writer that needs a record for each: the cells the
// workbook holds, and a sixty-fourth of MaxCells for those it does not. A range
// is a few bytes of a file however large it is.
func Covered(held, maxCells int) int { return held + maxCells/64 }

// The longest number format code, in UTF-16 code units, that a file of each
// form may hold: [MS-OI29500] 2.1, on ECMA-376 Part 1, 18.8.30, asks for fewer
// than 255 characters in SpreadsheetML; [MS-XLS] 2.4.126 and [MS-XLSB] BrtFmt
// allow 255 in the binary forms.
const (
	NumberFormatLength       = 254
	BinaryNumberFormatLength = 255
)

// FormatFits reports whether a number format code is at most n UTF-16 code
// units long.
func FormatFits(code string, n int) bool {
	if len(code) <= n {
		return true
	}
	units := 0
	for _, r := range code {
		units += utf16.RuneLen(r)
	}
	return units <= n
}

// expandFloor is what the compressed data of any file may expand to, whatever
// its size.
const expandFloor = 32 << 20

// Expanded is how much the compressed data within a file of size bytes may
// expand to, all together: MaxExpansionRatio times the size and no less than
// 32 MiB, within MaxTotalSize. Each piece on its own would pass a bound on one
// part, but a small file can hold many.
func Expanded(lim diag.Limits, size int64) int64 {
	lim = lim.WithDefaults()
	most := lim.MaxTotalSize
	if size <= most/lim.MaxExpansionRatio {
		most = size * lim.MaxExpansionRatio
	}
	return min(max(most, expandFloor), lim.MaxTotalSize)
}

// repeatedPictures is how much picture data an output may hold a second time
// and later.
const repeatedPictures = 64 << 20

// Repeats bounds what an output holds again of the same picture. A format that
// writes a picture at each place it is shown turns a small file into a huge one
// when one picture is shown thousands of times. The zero value is ready.
type Repeats struct {
	seen  map[*byte]bool
	spent int64
}

// Allow reports whether a picture may be written. The first time a picture is
// asked for it always may.
func (r *Repeats) Allow(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if !r.seen[&data[0]] {
		if r.seen == nil {
			r.seen = map[*byte]bool{}
		}
		r.seen[&data[0]] = true
		return true
	}
	if r.spent+int64(len(data)) > repeatedPictures {
		return false
	}
	r.spent += int64(len(data))
	return true
}
