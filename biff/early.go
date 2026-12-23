package biff

import (
	"errors"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/calc/tokens"
)

var errEarlyTokens = errors.New("biff: formula tokens that cannot be read")

// upgradeTokens rewrites the formula tokens of BIFF2 to BIFF5 as those of
// BIFF8, which differ in the widths of functions, names, references and
// strings (OpenOffice.org documentation of the file format, 3.9).
func (b *book) upgradeTokens(rgce, extra []byte, use tokens.Use) ([]byte, []byte, error) {
	in := fields{b: rgce}
	more := fields{b: extra}
	var out, outExtra []byte
	put := func(v ...int) {
		for _, x := range v {
			out = le.AppendUint16(out, uint16(x))
		}
	}
	offsets := use == tokens.SharedUse || use == tokens.NameUse || use == tokens.RuleUse
	// corner splits the row field of an address, which holds the flags, and
	// gives the row and the column field of BIFF8.
	corner := func(rowField, col int, relative bool) (int, int) {
		row := rowField & 0x3FFF
		if relative && rowField&0x8000 != 0 && row >= 0x2000 {
			row -= 0x4000
		}
		return row, col | rowField&0xC000
	}
	ref := func(relative bool) {
		row, col := corner(in.u16(), in.u8(), relative)
		put(row, col)
	}
	area := func(relative bool) {
		a, z, c1, c2 := in.u16(), in.u16(), in.u8(), in.u8()
		r1, f1 := corner(a, c1, relative)
		r2, f2 := corner(z, c2, relative)
		put(r1, r2, f1, f2)
	}
	// threeD reads the sheets of a BIFF5 three-dimensional token and gives
	// their place in a table of the kind BIFF8 has.
	threeD := func() (int, error) {
		if in.i16() >= 0 {
			return 0, errEarlyTokens // another workbook
		}
		in.skip(8)
		return b.selfSheets(in.i16(), in.i16())
	}
	for in.left() > 0 && !in.bad {
		id := in.u8()
		base := id
		if id >= 0x20 {
			base = id&0x1F | 0x20
		}
		out = append(out, byte(id))
		switch base {
		case 0x01, 0x02:
			row := in.u16()
			if b.version == 2 {
				put(row, in.u8())
			} else {
				put(row, in.u16())
			}
		case 0x17:
			u := utf16.Encode([]rune(b.decode(in.take(min(in.u8(), in.left())))))
			u = u[:min(len(u), 255)]
			out = append(out, byte(len(u)), 1)
			for _, c := range u {
				put(int(c))
			}
		case 0x19:
			flags := in.u8()
			out = append(out, byte(flags))
			size := func() int {
				if b.version == 2 {
					return in.u8()
				}
				return in.u16()
			}
			v := size()
			put(v)
			if flags&0x04 != 0 {
				for i := 0; i <= v && !in.bad; i++ {
					put(size())
				}
			}
		case 0x1C, 0x1D:
			out = append(out, byte(in.u8()))
		case 0x1E:
			put(in.u16())
		case 0x1F:
			out = append(out, in.fixed(8)...)
		case 0x20:
			if b.version == 2 {
				in.skip(6)
			} else {
				in.skip(7)
			}
			out = append(out, make([]byte, 7)...)
			cols, rows := more.u8(), more.u16()
			if cols == 0 {
				cols = 256
			}
			if rows == 0 || cols*rows > more.left() {
				return nil, nil, errEarlyTokens
			}
			outExtra = append(outExtra, byte(cols-1))
			outExtra = le.AppendUint16(outExtra, uint16(rows-1))
			for range cols * rows {
				kind := more.u8()
				outExtra = append(outExtra, byte(kind))
				if kind != 2 {
					outExtra = append(outExtra, more.fixed(8)...)
					continue
				}
				u := utf16.Encode([]rune(b.decode(more.take(min(more.u8(), more.left())))))
				outExtra = le.AppendUint16(outExtra, uint16(len(u)))
				outExtra = append(outExtra, 1)
				for _, c := range u {
					outExtra = le.AppendUint16(outExtra, c)
				}
			}
		case 0x21:
			if b.version <= 3 {
				put(in.u8())
			} else {
				put(in.u16())
			}
		case 0x22:
			out = append(out, byte(in.u8()))
			if b.version <= 3 {
				put(in.u8())
			} else {
				put(in.u16())
			}
		case 0x23:
			put(in.u16(), 0)
			switch b.version {
			case 2:
				in.skip(5)
			case 3, 4:
				in.skip(8)
			default:
				in.skip(12)
			}
		case 0x24, 0x2C:
			ref(base == 0x2C || offsets)
		case 0x25, 0x2D:
			area(base == 0x2D || offsets)
		case 0x26, 0x27, 0x28:
			var size int
			if b.version == 2 {
				in.skip(3)
				size = in.u8()
			} else {
				in.skip(4)
				size = in.u16()
			}
			put(0, 0, size)
			if base == 0x26 {
				n := more.u16()
				if n > more.left()/6 {
					return nil, nil, errEarlyTokens
				}
				outExtra = le.AppendUint16(outExtra, uint16(n))
				for range n {
					for _, v := range [4]int{more.u16(), more.u16(), more.u8(), more.u8()} {
						outExtra = le.AppendUint16(outExtra, uint16(v))
					}
				}
			}
		case 0x29, 0x2E, 0x2F:
			if b.version == 2 {
				put(in.u8())
			} else {
				put(in.u16())
			}
		case 0x2A:
			in.skip(3)
			put(0, 0)
		case 0x2B:
			in.skip(6)
			put(0, 0, 0, 0)
		case 0x39:
			if in.i16() >= 0 {
				return nil, nil, errEarlyTokens
			}
			in.skip(8)
			name := in.u16()
			in.skip(12)
			sheets, err := b.selfSheets(-2, -2)
			if err != nil {
				return nil, nil, err
			}
			put(sheets, name, 0)
		case 0x3A, 0x3C:
			sheets, err := threeD()
			if err != nil {
				return nil, nil, err
			}
			put(sheets)
			if base == 0x3A {
				ref(offsets)
			} else {
				in.skip(3)
				put(0, 0)
			}
		case 0x3B, 0x3D:
			sheets, err := threeD()
			if err != nil {
				return nil, nil, err
			}
			put(sheets)
			if base == 0x3B {
				area(offsets)
			} else {
				in.skip(6)
				put(0, 0, 0, 0)
			}
		default:
			if base < 0x03 || base > 0x16 {
				return nil, nil, errEarlyTokens
			}
		}
	}
	if in.bad || more.bad {
		return nil, nil, errEarlyTokens
	}
	return out, outExtra, nil
}

// selfSheets is the index of a run of this workbook's sheets.
func (b *book) selfSheets(first, last int) (int, error) {
	self := -1
	for i, s := range b.supBooks {
		if s.kind == bookSelf {
			self = i
			break
		}
	}
	if self < 0 {
		self = len(b.supBooks)
		b.supBooks = append(b.supBooks, supBook{kind: bookSelf})
	}
	x := xti{self, first, last}
	if i, ok := b.madeXTI[x]; ok {
		return i, nil
	}
	if len(b.xtis) >= 0xFFFF {
		return 0, errEarlyTokens
	}
	if b.madeXTI == nil {
		b.madeXTI = map[xti]int{}
	}
	b.madeXTI[x] = len(b.xtis)
	b.xtis = append(b.xtis, x)
	return len(b.xtis) - 1, nil
}
