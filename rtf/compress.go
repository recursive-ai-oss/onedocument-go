package rtf

import (
	"encoding/binary"
	"hash/crc32"

	"recursiveai.org/go/onedocument/diag"
)

// Compressed RTF ([MS-OXRTFCP]): a header of four little-endian 32-bit values,
// COMPSIZE, RAWSIZE, COMPTYPE and CRC, followed by the contents.
const (
	typeCompressed = 0x75465A4C // "LZFu"
	typeStored     = 0x414C454D // "MELA"
	headerSize     = 16
	windowSize     = 4096
	minMatch       = 2
	maxMatch       = 17
)

// preload is what the dictionary holds before the first byte ([MS-OXRTFCP]
// 2.1.3.1.2).
const preload = "{\\rtf1\\ansi\\mac\\deff0\\deftab720{\\fonttbl;}{\\f0\\fnil \\froman \\fswiss \\fmodern \\fscript " +
	"\\fdecor MS Sans SerifSymbolArialTimes New RomanCourier{\\colortbl\\red0\\green0\\blue0\r\n\\par " +
	"\\pard\\plain\\f0\\fs20\\b\\i\\u\\tab\\tx"

// checksum is the CRC of [MS-OXRTFCP] 2.1.3.2: the usual reflected CRC-32,
// started at zero and not inverted at the end.
func checksum(b []byte) uint32 { return ^crc32.Update(0xFFFFFFFF, crc32.IEEETable, b) }

// Compress returns data as a compressed RTF stream. data is normally RTF, but
// may be any bytes. It must be shorter than 2 GiB.
func Compress(data []byte) []byte {
	// The dictionary and the input as one buffer: position p is at place
	// p % windowSize of the ring the reader keeps.
	buf := append([]byte(preload), data...)
	out := make([]byte, headerSize, headerSize+len(data)/2+16)
	var head [1 << 12]int // the last position of each hash, plus one
	prev := make([]int32, windowSize)
	hash := func(p int) int { return (int(buf[p])<<4 ^ int(buf[p+1])) & (len(head) - 1) }
	insert := func(p int) {
		if p+1 < len(buf) {
			h := hash(p)
			delta := 0
			if head[h] > 0 && p-(head[h]-1) < windowSize {
				delta = p - (head[h] - 1)
			}
			prev[p%windowSize] = int32(delta)
			head[h] = p + 1
		}
	}
	for p := range len(preload) {
		insert(p)
	}
	control, bit := 0, 8
	item := func(reference bool) {
		if bit == 8 {
			control, bit = len(out), 0
			out = append(out, 0)
		}
		if reference {
			out[control] |= 1 << bit
		}
		bit++
	}
	reference := func(offset, length int) {
		item(true)
		v := offset<<4 | (length - minMatch)
		out = append(out, byte(v>>8), byte(v))
	}
	for p := len(preload); p < len(buf); {
		best, at := 0, 0
		if p+1 < len(buf) {
			limit := min(maxMatch, len(buf)-p)
			// A distance of a whole window would name the write position,
			// which marks the end.
			for c, tries := head[hash(p)]-1, 0; c >= 0 && p-c < windowSize && tries < 64; tries++ {
				n := 0
				for n < limit && buf[c+n] == buf[p+n] {
					n++
				}
				if n > best {
					best, at = n, c
					if n == limit {
						break
					}
				}
				d := int(prev[c%windowSize])
				if d == 0 {
					break
				}
				c -= d
			}
		}
		if best < minMatch {
			item(false)
			out = append(out, buf[p])
			best = 1
		} else {
			reference(at%windowSize, best)
		}
		for range best {
			insert(p)
			p++
		}
	}
	reference(len(buf)%windowSize, minMatch)
	putHeader(out, len(data), typeCompressed, checksum(out[headerSize:]))
	return out
}

// Store returns data as a compressed RTF stream that holds it as it is.
func Store(data []byte) []byte {
	out := append(make([]byte, headerSize, headerSize+len(data)), data...)
	putHeader(out, len(data), typeStored, 0)
	return out
}

func putHeader(out []byte, raw int, kind, crc uint32) {
	binary.LittleEndian.PutUint32(out, uint32(len(out)-4))
	binary.LittleEndian.PutUint32(out[4:], uint32(raw))
	binary.LittleEndian.PutUint32(out[8:], kind)
	binary.LittleEndian.PutUint32(out[12:], crc)
}

// DecompressOptions bounds [Decompress].
type DecompressOptions struct {
	// MaxOutput is the most bytes to produce. Zero means 256 MiB.
	MaxOutput int64
	// MaxRatio is the most bytes to produce per byte of input, checked for
	// output above 64 KiB, and always when it was set. Zero means 20; the
	// format cannot exceed about 8.
	MaxRatio int64
}

// Decompressed is the result of [Decompress].
type Decompressed struct {
	Data []byte
	// CRCVerified reports that the contents are compressed and match their
	// checksum. A stored stream has none.
	CRCVerified bool
	Defects     []diag.Defect
}

// Decompress reads a compressed RTF stream, in either of its forms.
//
// A stream without a whole header or of an unknown type fails with an error
// matching [diag.ErrFormat], and one over a bound with a [*diag.LimitError].
// A wrong checksum or size and a missing end marker are defects: what could be
// read is returned.
func Decompress(data []byte, o DecompressOptions) (Decompressed, error) {
	var res Decompressed
	if len(data) < headerSize {
		return res, diag.NewError(diag.ErrFormat, "rtf.header-truncated", diag.At("", 0), "shorter than the header of compressed RTF")
	}
	limit := o.MaxOutput
	if limit <= 0 {
		limit = 256 << 20
	}
	ratio := o.MaxRatio
	set := ratio > 0
	if !set {
		ratio = 20
	}
	var ratioLimit int64 = -1
	if ratio < limit/int64(len(data)) {
		ratioLimit = ratio * int64(len(data))
		if !set {
			ratioLimit = max(ratioLimit, 64<<10)
		}
	}
	over := func(n int64) error {
		if n > limit {
			return &diag.LimitError{Limit: "MaxOutput", Max: limit}
		}
		if ratioLimit >= 0 && n > ratioLimit {
			return &diag.LimitError{Limit: "MaxRatio", Max: ratio}
		}
		return nil
	}
	defect := func(code string, at int, message string) {
		res.Defects = append(res.Defects, diag.Defect{Code: code, Severity: diag.Repaired, Message: message, Location: diag.At("", int64(at))})
	}
	compSize := int64(binary.LittleEndian.Uint32(data))
	rawSize := int64(binary.LittleEndian.Uint32(data[4:]))
	body := data[headerSize:]
	if compSize+4 > int64(len(data)) || compSize < headerSize-4 {
		defect("rtf.compressed-size", 0, "the compressed size does not match the data")
	} else {
		body = data[headerSize : compSize+4]
	}
	switch binary.LittleEndian.Uint32(data[8:]) {
	case typeStored:
		if rawSize > int64(len(body)) {
			defect("rtf.raw-size", 4, "the stored data is shorter than its stated size")
			rawSize = int64(len(body))
		}
		if err := over(rawSize); err != nil {
			return res, err
		}
		res.Data = append([]byte{}, body[:rawSize]...)
		return res, nil
	case typeCompressed:
	default:
		return res, diag.NewError(diag.ErrFormat, "rtf.unknown-compression", diag.At("", 8), "unknown compression type")
	}
	if checksum(body) == binary.LittleEndian.Uint32(data[12:]) {
		res.CRCVerified = true
	} else {
		defect("rtf.crc-mismatch", 12, "the checksum does not match the data")
	}
	var window [windowSize]byte
	write := copy(window[:], preload)
	out := make([]byte, 0, min(rawSize, limit, int64(len(body))*9, 1<<20))
	for i := 0; ; {
		if i >= len(body) {
			break
		}
		control := body[i]
		i++
		for bit := range 8 {
			if control&(1<<bit) == 0 {
				if i >= len(body) {
					break
				}
				window[write] = body[i]
				out = append(out, body[i])
				write = (write + 1) % windowSize
				i++
				continue
			}
			if i+1 >= len(body) {
				i = len(body)
				break
			}
			v := int(body[i])<<8 | int(body[i+1])
			i += 2
			offset, length := v>>4, v&15+minMatch
			if offset == write {
				res.Data = out
				if int64(len(out)) != rawSize {
					defect("rtf.raw-size", 4, "the decompressed size differs from the stated one")
				}
				return res, over(int64(len(out)))
			}
			for k := range length {
				b := window[(offset+k)%windowSize]
				window[write] = b
				out = append(out, b)
				write = (write + 1) % windowSize
			}
		}
		if err := over(int64(len(out))); err != nil {
			return Decompressed{Defects: res.Defects}, err
		}
	}
	defect("rtf.missing-end", len(data), "the end marker is missing")
	res.Data = out
	return res, over(int64(len(out)))
}
