// Package cfbio reads compound files ([MS-CFB]). It is the seam behind which
// the container can be replaced; at present it lists what a file holds.
package cfbio

import (
	"encoding/binary"
	"io"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/diag"
)

// Magic starts every compound file.
const Magic = "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"

// Entry is a stream or storage.
type Entry struct {
	Name    string
	Storage bool
}

const (
	headerLen  = 512
	entryLen   = 128
	headerFATs = 109        // DIFAT entries in the header (2.2)
	maxSector  = 0xFFFFFFFA // higher values are markers (2.1)
	noStream   = 0xFFFFFFFF
)

var le = binary.LittleEndian

type file struct {
	r     io.ReaderAt
	shift uint
	count int64 // sectors in the file
	fats  []uint32
}

func damaged(msg string) error {
	return diag.NewError(diag.ErrFormat, "packaging.damaged", diag.Location{}, msg)
}

func (f *file) sector(n uint32, p []byte, at int) error {
	if int64(n) >= f.count {
		return damaged("a compound file sector is outside the file")
	}
	off := (int64(n)+1)<<f.shift + int64(at)
	if got, err := f.r.ReadAt(p, off); got < len(p) {
		if err == nil || err == io.EOF {
			return damaged("the compound file is truncated")
		}
		return err
	}
	return nil
}

// next follows the allocation table.
func (f *file) next(n uint32) (uint32, error) {
	per := uint32(1) << (f.shift - 2)
	if n/per >= uint32(len(f.fats)) {
		return 0, damaged("the compound file allocation table is short")
	}
	var b [4]byte
	err := f.sector(f.fats[n/per], b[:], int(n%per)*4)
	return le.Uint32(b[:]), err
}

// RootEntries returns the streams and storages directly in the root storage.
func RootEntries(r io.ReaderAt, size int64, lim diag.Limits) ([]Entry, error) {
	lim = lim.WithDefaults()
	var h [headerLen]byte
	if n, err := r.ReadAt(h[:], 0); n < headerLen {
		if err == nil || err == io.EOF {
			return nil, damaged("the compound file is truncated")
		}
		return nil, err
	}
	shift := uint(le.Uint16(h[30:]))
	if string(h[:8]) != Magic || shift != 9 && shift != 12 {
		return nil, damaged("not a compound file")
	}
	f := &file{r: r, shift: shift, count: size>>shift - 1}
	if size&(1<<shift-1) != 0 {
		f.count++ // a short last sector
	}
	nFAT := int64(le.Uint32(h[44:]))
	if nFAT > f.count {
		return nil, damaged("the compound file declares too many table sectors")
	}
	for i := 0; i < headerFATs && int64(len(f.fats)) < nFAT; i++ {
		f.fats = append(f.fats, le.Uint32(h[76+4*i:]))
	}
	sec := make([]byte, 1<<shift)
	for difat, steps := le.Uint32(h[68:]), int64(0); int64(len(f.fats)) < nFAT && difat <= maxSector; steps++ {
		if steps > f.count {
			return nil, damaged("the compound file table chain loops")
		}
		if err := f.sector(difat, sec, 0); err != nil {
			return nil, err
		}
		for i := 0; i < len(sec)-4 && int64(len(f.fats)) < nFAT; i += 4 {
			f.fats = append(f.fats, le.Uint32(sec[i:]))
		}
		difat = le.Uint32(sec[len(sec)-4:])
	}

	var dir []byte
	for s, steps := le.Uint32(h[48:]), int64(0); s <= maxSector; steps++ {
		if steps > f.count {
			return nil, damaged("the compound file directory chain loops")
		}
		if len(dir)/entryLen >= lim.MaxParts+int(len(sec))/entryLen {
			return nil, &diag.LimitError{Limit: "MaxParts", Max: int64(lim.MaxParts)}
		}
		if err := f.sector(s, sec, 0); err != nil {
			return nil, err
		}
		dir = append(dir, sec...)
		var err error
		if s, err = f.next(s); err != nil {
			return nil, err
		}
	}
	n := uint32(len(dir) / entryLen)
	if n == 0 {
		return nil, damaged("the compound file has no directory")
	}
	// The root's children form a binary tree of siblings (2.6.4).
	var out []Entry
	seen := make([]bool, n)
	stack := []uint32{le.Uint32(dir[76:])}
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if id == noStream || id == 0 || id >= n || seen[id] {
			continue
		}
		seen[id] = true
		e := dir[id*entryLen : (id+1)*entryLen]
		stack = append(stack, le.Uint32(e[68:]), le.Uint32(e[72:]))
		length := int(le.Uint16(e[64:]))
		if e[66] != 1 && e[66] != 2 || length < 2 || length > 64 {
			continue
		}
		name := make([]uint16, length/2-1)
		for i := range name {
			name[i] = le.Uint16(e[2*i:])
		}
		out = append(out, Entry{Name: string(utf16.Decode(name)), Storage: e[66] == 1})
	}
	return out, nil
}
