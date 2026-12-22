package officecrypt

import (
	"math/bits"
	"unicode/utf16"
)

// XORCipher is XOR obfuscation ([MS-OFFCRYPTO] 2.3.7). It hides nothing from anyone
// who looks: the key can be recovered from the file, and only the first 15
// bytes of a password count.
type XORCipher struct {
	array         [16]byte
	key, verifier uint16 // method 1, of workbooks
}

// Info says that the file is obfuscated.
func (x *XORCipher) Info() Info { return Info{Scheme: XOR, Cipher: "XOR", KeyBits: 16} }

var xorPad = [15]byte{0xBB, 0xFF, 0xFF, 0xBA, 0xFF, 0xFF, 0xB9, 0x80, 0x00, 0xBE, 0x0F, 0x00, 0xBF, 0x0F, 0x00}

var xorInitial = [15]uint16{0xE1F0, 0x1D0F, 0xCC9C, 0x84C0, 0x110C, 0x0E10, 0xF1CE, 0x313E,
	0x1872, 0xE139, 0xD40F, 0x84F9, 0x280C, 0xA96A, 0x4EC3}

var xorMatrix = [105]uint16{
	0xAEFC, 0x4DD9, 0x9BB2, 0x2745, 0x4E8A, 0x9D14, 0x2A09,
	0x7B61, 0xF6C2, 0xFDA5, 0xEB6B, 0xC6F7, 0x9DCF, 0x2BBF,
	0x4563, 0x8AC6, 0x05AD, 0x0B5A, 0x16B4, 0x2D68, 0x5AD0,
	0x0375, 0x06EA, 0x0DD4, 0x1BA8, 0x3750, 0x6EA0, 0xDD40,
	0xD849, 0xA0B3, 0x5147, 0xA28E, 0x553D, 0xAA7A, 0x44D5,
	0x6F45, 0xDE8A, 0xAD35, 0x4A4B, 0x9496, 0x390D, 0x721A,
	0xEB23, 0xC667, 0x9CEF, 0x29FF, 0x53FE, 0xA7FC, 0x5FD9,
	0x47D3, 0x8FA6, 0x0F6D, 0x1EDA, 0x3DB4, 0x7B68, 0xF6D0,
	0xB861, 0x60E3, 0xC1C6, 0x93AD, 0x377B, 0x6EF6, 0xDDEC,
	0x45A0, 0x8B40, 0x06A1, 0x0D42, 0x1A84, 0x3508, 0x6A10,
	0xAA51, 0x4483, 0x8906, 0x022D, 0x045A, 0x08B4, 0x1168,
	0x76B4, 0xED68, 0xCAF1, 0x85C3, 0x1BA7, 0x374E, 0x6E9C,
	0x3730, 0x6E60, 0xDCC0, 0xA9A1, 0x4363, 0x86C6, 0x1DAD,
	0x3331, 0x6662, 0xCCC4, 0x89A9, 0x0373, 0x06E6, 0x0DCC,
	0x1021, 0x2042, 0x4084, 0x8108, 0x1231, 0x2462, 0x48C4,
}

// windows1252 are the characters of the bytes 0x80 to 0x9F of the code page
// in which passwords are turned into bytes.
var windows1252 = [32]rune{0x20AC, -1, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160,
	0x2039, 0x0152, -1, 0x017D, -1, -1, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC,
	0x2122, 0x0161, 0x203A, 0x0153, -1, 0x017E, 0x0178}

// ansi converts a password to the Windows Latin code page, the one assumed for
// all files. A character it lacks becomes '?'.
func ansi(password string) []byte {
	var b []byte
	for _, r := range password {
		c := byte('?')
		if r < 0x80 || r >= 0xA0 && r <= 0xFF {
			c = byte(r)
		} else {
			for i, w := range windows1252 {
				if w == r {
					c = byte(0x80 + i)
				}
			}
		}
		b = append(b, c)
	}
	return b[:min(len(b), 15)]
}

// lowBytes is the other conversion of 2.3.7.4: the low byte of each code unit,
// or the high byte where the low one is zero.
func lowBytes(password string) []byte {
	var b []byte
	for _, u := range utf16.Encode([]rune(password)) {
		c := byte(u)
		if c == 0 {
			c = byte(u >> 8)
		}
		b = append(b, c)
	}
	return b[:min(len(b), 15)]
}

// verifier16 is CreatePasswordVerifier_Method1 (2.3.7.1).
func verifier16(pw []byte) uint16 {
	var v uint16
	step := func(c byte) { v = (v>>14&1 | v<<1&0x7FFF) ^ uint16(c) }
	for i := len(pw) - 1; i >= 0; i-- {
		step(pw[i])
	}
	step(byte(len(pw)))
	return v ^ 0xCE4B
}

// xorKey is CreateXorKey_Method1 (2.3.7.2), for 1 to 15 bytes.
func xorKey(pw []byte) uint16 {
	key := xorInitial[len(pw)-1]
	at := len(xorMatrix) - 1
	for i := len(pw) - 1; i >= 0; i-- {
		c := pw[i]
		for range 7 {
			if c&0x40 != 0 {
				key ^= xorMatrix[at]
			}
			c <<= 1
			at--
		}
	}
	return key
}

// newXOR1 makes the array of method 1 (2.3.7.2) for 1 to 15 bytes.
func newXOR1(pw []byte) *XORCipher {
	x := &XORCipher{key: xorKey(pw), verifier: verifier16(pw)}
	for i := range x.array {
		var b byte
		if i < len(pw) {
			b = pw[i]
		} else {
			b = xorPad[i-len(pw)]
		}
		k := byte(x.key)
		if i&1 == 1 {
			k = byte(x.key >> 8)
		}
		x.array[i] = bits.RotateLeft8(b^k, -1)
	}
	return x
}

// key32 is CreatePasswordVerifier_Method2 (2.3.7.4).
func key32(pw []byte) uint32 {
	if len(pw) == 0 {
		return 0
	}
	return uint32(xorKey(pw))<<16 | uint32(verifier16(pw))
}

// newXOR2 makes the array of method 2 (2.3.7.5) for 1 to 15 bytes.
func newXOR2(pw []byte) *XORCipher {
	key := key32(pw)
	x := &XORCipher{}
	for i := range x.array {
		var b byte
		if i < len(pw) {
			b = pw[i]
		} else {
			b = xorPad[i-len(pw)]
		}
		k := byte(key >> 16)
		if i&1 == 1 {
			k = byte(key >> 24)
		}
		x.array[i] = bits.RotateLeft8(b^k, -1)
	}
	return x
}
