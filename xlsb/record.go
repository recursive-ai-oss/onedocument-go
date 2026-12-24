package xlsb

import (
	"bufio"
	"encoding/binary"
	"io"
	"iter"
	"math"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
)

// MaxRecordType is the largest record type the format can hold.
const MaxRecordType = 1<<14 - 1

// maxRecordSize is the largest size four bytes of seven bits can hold.
const maxRecordSize = 1<<28 - 1

// Record is one record of a binary part ([MS-XLSB] 2.1.4).
type Record struct {
	Type int
	Data []byte
}

// AppendRecord appends a record to dst, with the shortest header that holds
// it. A type outside 0 to [MaxRecordType], or data of 256 MiB or more, gives an
// error matching [diag.ErrInvalid] and dst unchanged.
func AppendRecord(dst []byte, r Record) ([]byte, error) {
	if r.Type < 0 || r.Type > MaxRecordType || len(r.Data) > maxRecordSize {
		return dst, diag.NewError(diag.ErrInvalid, "xlsb.record-invalid", diag.Location{}, "the format cannot hold such a record")
	}
	return append(appendHeader(dst, r.Type, len(r.Data)), r.Data...), nil
}

func appendHeader(dst []byte, typ, size int) []byte {
	if typ < 0x80 {
		dst = append(dst, byte(typ))
	} else {
		dst = append(dst, byte(typ)|0x80, byte(typ>>7))
	}
	for size >= 0x80 {
		dst = append(dst, byte(size)|0x80)
		size >>= 7
	}
	return append(dst, byte(size))
}

func truncated() error {
	return diag.NewError(diag.ErrFormat, "xlsb.record-truncated", diag.Location{}, "a record passes the end of its part")
}

// header reads a record header from b and returns its length, or 0 when b ends
// inside it. The high bit of a fourth size byte is ignored.
func header(b []byte) (typ, size, n int) {
	if len(b) == 0 {
		return 0, 0, 0
	}
	typ, n = int(b[0]&0x7F), 1
	if b[0]&0x80 != 0 {
		if len(b) < 2 {
			return 0, 0, 0
		}
		typ |= int(b[1]&0x7F) << 7
		n = 2
	}
	for i := range 4 {
		if n >= len(b) {
			return 0, 0, 0
		}
		c := b[n]
		n++
		size |= int(c&0x7F) << (7 * i)
		if c&0x80 == 0 {
			break
		}
	}
	return typ, size, n
}

// Records iterates over the records of a part held in memory. The data of each
// is a slice of part. Damage ends the iteration with an error matching
// [diag.ErrFormat].
func Records(part []byte) iter.Seq2[Record, error] {
	return func(yield func(Record, error) bool) {
		for len(part) > 0 {
			typ, size, n := header(part)
			if n == 0 || size > len(part)-n {
				yield(Record{}, truncated())
				return
			}
			if !yield(Record{typ, part[n : n+size : n+size]}, nil) {
				return
			}
			part = part[n+size:]
		}
	}
}

// Reader reads records from a stream.
type Reader struct {
	r   *bufio.Reader
	buf []byte
	lim diag.Limits
	n   int
	err error
}

// NewReader returns a Reader of the records in r. The MaxRecordSize and
// MaxPartSize of [WithLimits] bound the size a record may declare, and
// MaxRecordCount the records read; without it the defaults apply. The other
// options change nothing here.
func NewReader(r io.Reader, opts ...Option) *Reader {
	return &Reader{r: bufio.NewReaderSize(r, 32<<10), lim: newConfig(opts).lim.WithDefaults()}
}

// Next returns the next record, whose data is valid until the following call.
// It returns io.EOF after the last one.
func (r *Reader) Next() (Record, error) {
	if r.err != nil {
		return Record{}, r.err
	}
	rec, err := r.next()
	r.err = err
	return rec, err
}

func (r *Reader) next() (Record, error) {
	head, err := r.r.Peek(6)
	if len(head) == 0 {
		if err == nil {
			err = io.EOF
		}
		return Record{}, err
	}
	typ, size, n := header(head)
	if n == 0 {
		if err != nil && err != io.EOF {
			return Record{}, err
		}
		return Record{}, truncated()
	}
	r.n++
	if err := recordLimit(r.lim, r.n, size); err != nil {
		return Record{}, err
	}
	if int64(size) > r.lim.MaxPartSize {
		return Record{}, limits.Exceeded("MaxPartSize", r.lim.MaxPartSize, diag.Location{})
	}
	// Most records are already in the buffer whole, and can be given out of
	// it: it stands until the reader is asked for more.
	if size <= r.r.Buffered()-n {
		rec, err := r.r.Peek(n + size)
		if err != nil {
			return Record{}, err
		}
		_, err = r.r.Discard(n + size)
		return Record{typ, rec[n : n+size : n+size]}, err
	}
	if _, err := r.r.Discard(n); err != nil {
		return Record{}, err
	}
	// The buffer grows with what arrives, not with what is declared.
	r.buf = r.buf[:0]
	for len(r.buf) < size {
		step := min(size-len(r.buf), 64<<10)
		at := len(r.buf)
		// Not append(r.buf, make(...)...), which allocates where the compiler
		// does not see through it.
		r.buf = slices.Grow(r.buf, step)[:at+step]
		if _, err := io.ReadFull(r.r, r.buf[at:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				err = truncated()
			}
			return Record{}, err
		}
	}
	return Record{typ, r.buf}, nil
}

// fields is a cursor over the data of one record. Reading past the end sets
// bad and yields zeroes.
type fields struct {
	b   []byte
	bad bool
}

var zeroes [16]byte

func (f *fields) take(n int) []byte {
	if n < 0 || n > len(f.b) {
		f.bad, f.b = true, nil
		return zeroes[:max(min(n, len(zeroes)), 0)]
	}
	v := f.b[:n:n]
	f.b = f.b[n:]
	return v
}

func (f *fields) u8() int       { return int(f.take(1)[0]) }
func (f *fields) u16() int      { return int(binary.LittleEndian.Uint16(f.take(2))) }
func (f *fields) u32() int      { return int(binary.LittleEndian.Uint32(f.take(4))) }
func (f *fields) i32() int      { return int(int32(binary.LittleEndian.Uint32(f.take(4)))) }
func (f *fields) f64() float64  { return math.Float64frombits(binary.LittleEndian.Uint64(f.take(8))) }
func (f *fields) flag32() bool  { return f.u32() != 0 }
func (f *fields) chars() []byte { return f.wideBytes(f.u32()) }

func (f *fields) wideBytes(n int) []byte {
	if n > len(f.b)/2 {
		f.bad, f.b = true, nil
		return nil
	}
	return f.take(2 * n)
}

// wide reads an XLWideString.
func (f *fields) wide() string { return decodeUTF16(f.chars()) }

// nullable reads an XLNullableWideString, "" when it is null.
func (f *fields) nullable() string {
	n := f.u32()
	if n == 0xFFFFFFFF {
		return ""
	}
	return decodeUTF16(f.wideBytes(n))
}

func appendUTF8(dst, b []byte) []byte {
	for i := 0; i+1 < len(b); i += 2 {
		r := rune(b[i]) | rune(b[i+1])<<8
		if utf16.IsSurrogate(r) {
			if i+3 < len(b) {
				if p := utf16.DecodeRune(r, rune(b[i+2])|rune(b[i+3])<<8); p != utf8.RuneError {
					dst = utf8.AppendRune(dst, p)
					i += 2
					continue
				}
			}
			r = utf8.RuneError
		}
		dst = utf8.AppendRune(dst, r)
	}
	return dst
}

func decodeUTF16(b []byte) string {
	var buf [64]byte
	return string(appendUTF8(buf[:0], b))
}

// rfx is an RfX: rows and columns from 0, inclusive.
type rfx struct{ r1, r2, c1, c2 int }

func (f *fields) rfx() rfx { return rfx{f.u32(), f.u32(), f.u32(), f.u32()} }

// body builds the data of one record.
type body []byte

func (b *body) u8(v ...int) {
	for _, x := range v {
		*b = append(*b, byte(x))
	}
}

func (b *body) u16(v ...int) {
	for _, x := range v {
		*b = binary.LittleEndian.AppendUint16(*b, uint16(x))
	}
}

func (b *body) u32(v ...int) {
	for _, x := range v {
		*b = binary.LittleEndian.AppendUint32(*b, uint32(x))
	}
}

func (b *body) flag32(v ...bool) {
	for _, x := range v {
		if x {
			b.u32(1)
		} else {
			b.u32(0)
		}
	}
}

func (b *body) f64(v ...float64) {
	for _, x := range v {
		*b = binary.LittleEndian.AppendUint64(*b, math.Float64bits(x))
	}
}

func (b *body) wide(s string) {
	at := len(*b)
	b.u32(0)
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			h, l := utf16.EncodeRune(r)
			b.u16(int(h), int(l))
			n += 2
		} else {
			b.u16(int(r))
			n++
		}
	}
	binary.LittleEndian.PutUint32((*b)[at:], uint32(n))
}

// nullable writes "" as the null string.
func (b *body) nullable(s string) {
	if s == "" {
		b.u32(0xFFFFFFFF)
		return
	}
	b.wide(s)
}

func (b *body) rfx(r rfx) { b.u32(r.r1, r.r2, r.c1, r.c2) }

// recordLimit checks the n-th record of a stream, of size bytes of data.
func recordLimit(lim diag.Limits, n, size int) error {
	if n > lim.MaxRecordCount {
		return limits.Exceeded("MaxRecordCount", int64(lim.MaxRecordCount), diag.Location{})
	}
	if size > lim.MaxRecordSize {
		return limits.Exceeded("MaxRecordSize", int64(lim.MaxRecordSize), diag.Location{})
	}
	return nil
}
