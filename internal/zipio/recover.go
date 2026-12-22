package zipio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"

	"recursiveai.org/go/onearchive/flate"

	"recursiveai.org/go/onedocument/diag"
)

const localLen = 30 // the fixed part of a local file header (APPNOTE 4.3.7)

// recoverEntries finds the entries of an archive whose central directory cannot
// be used by scanning for local file headers.
func recoverEntries(r io.ReaderAt, size int64, lim diag.Limits) (*Reader, error) {
	var sig [4]byte
	if _, err := r.ReadAt(sig[:], 0); err != nil || string(sig[:]) != "PK\x03\x04" {
		return nil, errors.New("not a zip archive")
	}
	if size > lim.MaxPartSize {
		return nil, limit("MaxPartSize", lim.MaxPartSize, "")
	}
	data := make([]byte, size)
	if n, err := r.ReadAt(data, 0); n != len(data) {
		return nil, err
	}
	out := &Reader{}
	note := func(off int, name, msg string) {
		if len(out.damage) < lim.MaxDefects {
			out.damage = append(out.damage, diag.Defect{Code: "packaging.zip-damaged", Severity: diag.Repaired,
				Message: msg, Location: diag.At(name, int64(off))})
		}
	}
	note(0, "", "the zip directory is unusable; entries were found by scanning")
	le := binary.LittleEndian
	// Headers inside damaged data could otherwise make the same bytes be
	// inflated over and over.
	budget := 4*size + 1<<20
	var produced int64
	for pos := 0; ; {
		i := bytes.Index(data[pos:], []byte("PK\x03\x04"))
		if i < 0 {
			break
		}
		pos += i
		if len(data)-pos < localLen {
			break
		}
		h := data[pos:]
		start := localLen + int(le.Uint16(h[26:])) + int(le.Uint16(h[28:]))
		if start > len(h) {
			pos += 4
			continue
		}
		e := Header{
			VersionNeeded: le.Uint16(h[4:]), Flags: le.Uint16(h[6:]), Method: le.Uint16(h[8:]),
			DOSTime: le.Uint16(h[10:]), DOSDate: le.Uint16(h[12:]), CRC32: le.Uint32(h[14:]),
			CompressedSize: uint64(le.Uint32(h[18:])), Size: uint64(le.Uint32(h[22:])),
			Name:  string(h[localLen : localLen+int(le.Uint16(h[26:]))]),
			Extra: bytes.Clone(h[localLen+int(le.Uint16(h[26:])) : start]),
		}
		body := h[start:]
		end := -1
		if e.Flags&flagDescriptor == 0 || e.CompressedSize != 0 {
			if e.CompressedSize <= uint64(len(body)) {
				end = int(e.CompressedSize)
			}
		} else if e.Method == Deflate && budget > 0 {
			src := bytes.NewReader(body)
			sum := crc32.NewIEEE()
			room := min(lim.MaxPartSize, lim.MaxTotalSize-produced, budget*int64(lim.MaxExpansionRatio))
			// The stream ends before the input does, and room bounds it here.
			z := flate.NewReader(src, flate.WithTrailingData(),
				flate.WithLimits(flate.Limits{MaxTotalSize: flate.Unlimited, MaxExpansionRatio: flate.Unlimited}))
			n, err := io.Copy(sum, io.LimitReader(z, room+1))
			used := z.InputOffset()
			budget -= used
			if n > room && room < budget*int64(lim.MaxExpansionRatio) {
				return nil, limit("MaxTotalSize", lim.MaxTotalSize, e.Name)
			}
			if err == nil && n <= room {
				end = int(used)
				e.CompressedSize, e.Size, e.CRC32 = uint64(used), uint64(n), sum.Sum32()
				produced += n
			}
		} else if e.Method == Store {
			// The descriptor that follows states the length before it.
			for at := 0; ; {
				j := bytes.Index(body[at:], []byte("PK\x07\x08"))
				if j < 0 || len(body)-at-j < 16 {
					break
				}
				at += j
				if int(le.Uint32(body[at+8:])) == at {
					end = at
					e.CompressedSize, e.Size, e.CRC32 = uint64(at), uint64(at), le.Uint32(body[at+4:])
					break
				}
				at += 4
			}
		}
		if end < 0 {
			note(pos, e.Name, "an entry could not be recovered")
			pos += 4
			continue
		}
		if len(out.entries) >= lim.MaxParts {
			return nil, limit("MaxParts", int64(lim.MaxParts), "")
		}
		out.entries = append(out.entries, &Entry{Header: e, data: body[:end:end], lim: lim})
		pos += start + end
	}
	if len(out.entries) == 0 {
		return nil, errors.New("no entries could be recovered")
	}
	return out, nil
}
