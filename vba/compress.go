package vba

import (
	"encoding/binary"

	"recursiveai.org/go/onedocument/diag"
)

// chunkSize is what a CompressedChunk decompresses to, the last one excepted
// ([MS-OVBA] 2.4.1.1.3).
const chunkSize = 4096

// copyBits is the width of the offset of a CopyToken written at pos bytes into
// its chunk ([MS-OVBA] 2.4.1.3.19.1).
func copyBits(pos int) int {
	bits := 4
	for 1<<bits < pos {
		bits++
	}
	return bits
}

// Decompress expands a CompressedContainer ([MS-OVBA] 2.4.1), which is how a
// project stores its dir stream and the source of its modules. No more than
// max bytes come out; max of 0 or less means the default MaxPartSize of
// [diag.Limits].
//
// Damaged input gives what was decoded before the damage together with an
// error matching [diag.ErrFormat]. Output over max gives its first max bytes
// and an error matching [diag.ErrLimit].
func Decompress(data []byte, max int64) ([]byte, error) {
	if max <= 0 {
		max = diag.Limits{}.WithDefaults().MaxPartSize
	}
	bad := func(out []byte, at int, msg string) ([]byte, error) {
		return out, diag.NewError(diag.ErrFormat, "vba.bad-compression", diag.Location{Offset: int64(at), HasOffset: true}, msg)
	}
	if len(data) == 0 || data[0] != 1 {
		return bad(nil, 0, "the container does not begin with its signature byte")
	}
	var out []byte
	for at := 1; at < len(data); {
		if int64(len(out)) > max {
			break
		}
		if at+2 > len(data) {
			return bad(out, at, "a chunk header is cut short")
		}
		h := binary.LittleEndian.Uint16(data[at:])
		if h&0x7000 != 0x3000 {
			return bad(out, at, "a chunk does not have the chunk signature")
		}
		size := int(h&0x0FFF) + 3
		end := min(at+size, len(data))
		cut := at+size > len(data)
		at += 2
		if h&0x8000 == 0 {
			out = append(out, data[at:end]...)
			if cut || size != chunkSize+2 {
				return bad(out, at, "a raw chunk does not hold 4096 bytes")
			}
			at = end
			continue
		}
		start := len(out)
		for at < end {
			flags := data[at]
			at++
			for bit := 0; bit < 8 && at < end; bit++ {
				if flags&(1<<bit) == 0 {
					if len(out)-start >= chunkSize {
						return bad(out, at, "a chunk holds more than 4096 bytes")
					}
					out = append(out, data[at])
					at++
					continue
				}
				if at+2 > end {
					return bad(out, at, "a copy token is cut short")
				}
				token := int(binary.LittleEndian.Uint16(data[at:]))
				bits := copyBits(len(out) - start)
				length := token&(0xFFFF>>bits) + 3
				offset := token>>(16-bits) + 1
				if offset > len(out)-start {
					return bad(out, at, "a copy token points before its chunk")
				}
				if len(out)-start+length > chunkSize {
					return bad(out, at, "a chunk holds more than 4096 bytes")
				}
				at += 2
				for range length {
					out = append(out, out[len(out)-offset])
				}
			}
		}
		if cut {
			return bad(out, at, "a chunk is cut short")
		}
	}
	if int64(len(out)) > max {
		return out[:max], &diag.LimitError{Limit: "MaxPartSize", Max: max}
	}
	return out, nil
}

// Compress returns data as a CompressedContainer ([MS-OVBA] 2.4.1).
// [Decompress] gives data back exactly.
func Compress(data []byte) []byte {
	out := []byte{1}
	for len(data) > 0 {
		n := min(len(data), chunkSize)
		out = appendChunk(out, data[:n])
		data = data[n:]
	}
	return out
}

// appendChunk appends one CompressedChunk, matching as 2.4.1.3.19.4 does: the
// longest sequence earlier in the chunk, the nearest of equally long ones. A
// chain of the positions that begin with the same three bytes stands in for a
// scan of all of them.
func appendChunk(out, data []byte) []byte {
	head := len(out)
	out = append(out, 0, 0)
	var (
		last  = map[[3]byte]int{} // position+1 of the latest occurrence
		prior [chunkSize]int      // position+1 of the one before each
		known int
	)
	for at := 0; at < len(data); {
		flagsAt, flags := len(out), byte(0)
		out = append(out, 0)
		for bit := 0; bit < 8 && at < len(data); bit++ {
			for ; known < at; known++ {
				if known+3 <= len(data) {
					k := [3]byte(data[known:])
					prior[known], last[k] = last[k], known+1
				}
			}
			bits := copyBits(at)
			longest := min(0xFFFF>>bits+3, len(data)-at)
			best, offset := 0, 0
			if longest >= 3 {
				for c := last[[3]byte(data[at:])]; c > 0 && best < longest; c = prior[c-1] {
					from, n := c-1, 0
					for n < longest && data[from+n] == data[at+n] {
						n++
					}
					if n > best {
						best, offset = n, at-from
					}
				}
			}
			if best < 3 {
				out = append(out, data[at])
				at++
				continue
			}
			out = binary.LittleEndian.AppendUint16(out, uint16((offset-1)<<(16-bits)|(best-3)))
			flags |= 1 << bit
			at += best
		}
		out[flagsAt] = flags
	}
	size := len(out) - head - 2
	if size <= chunkSize {
		binary.LittleEndian.PutUint16(out[head:], uint16(0xB000|(size-1)))
		return out
	}
	// Data that does not compress is stored as it is (2.4.1.3.10). A raw
	// chunk is always 4096 bytes, so a shorter rest is written as two chunks
	// rather than padded with zeros, which would change it.
	if len(data) < chunkSize {
		return appendChunk(appendChunk(out[:head], data[:len(data)/2]), data[len(data)/2:])
	}
	binary.LittleEndian.PutUint16(out[head:], 0x3FFF)
	return append(out[:head+2], data...)
}
