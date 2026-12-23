package biff

import (
	"encoding/binary"
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
)

var le = binary.LittleEndian

// MaxRecordData is the most bytes one BIFF8 record holds ([MS-XLS] 2.1.4).
// Longer content goes on in Continue records.
const MaxRecordData = 8224

// Record is one record of a workbook stream: its type and its data.
type Record struct {
	Type uint16
	Data []byte
}

// Reader reads the records of a stream one at a time. A Continue record is a
// record of its own.
type Reader struct {
	r    io.Reader
	lim  diag.Limits
	read int64
	n    int
	err  error
}

// NewReader reads records from r, a workbook stream taken out of its compound
// file, or the whole of a BIFF2 to BIFF4 file. The MaxTotalSize of
// [WithLimits] bounds the bytes read; the other options change nothing here.
func NewReader(r io.Reader, opts ...Option) *Reader {
	return &Reader{r: r, lim: newConfig(opts).lim.WithDefaults()}
}

// Next returns the next record, whose data is the caller's to keep. The error
// is [io.EOF] after the last record, and matches [diag.ErrFormat] when the
// stream ends inside one.
func (r *Reader) Next() (Record, error) {
	if r.err != nil {
		return Record{}, r.err
	}
	fail := func(err error) (Record, error) {
		r.err = err
		return Record{}, err
	}
	cut := func(err error) (Record, error) {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			err = diag.NewError(diag.ErrFormat, "xls.truncated-record", diag.At("", r.read), "the stream ends inside a record")
		}
		return fail(err)
	}
	var head [4]byte
	if _, err := io.ReadFull(r.r, head[:]); err != nil {
		if err == io.EOF {
			return fail(io.EOF)
		}
		return cut(err)
	}
	n := int(le.Uint16(head[2:]))
	if int64(n)+4 > r.lim.MaxTotalSize-r.read {
		return fail(limits.Exceeded("MaxTotalSize", r.lim.MaxTotalSize, diag.Location{}))
	}
	r.n++
	if err := recordLimit(r.lim, r.n, n); err != nil {
		return fail(err)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r.r, data); err != nil {
		return cut(err)
	}
	r.read += int64(n) + 4
	return Record{Type: le.Uint16(head[:]), Data: data}, nil
}

// AppendRecord appends a record to a stream. The data is written as one record
// and may be no longer than 65,535 bytes; BIFF8 readers expect at most
// [MaxRecordData].
func AppendRecord(b []byte, rec Record) ([]byte, error) {
	if len(rec.Data) > 0xFFFF {
		return b, diag.NewError(diag.ErrUnsupported, "xls.record-too-long", diag.Location{}, "a record holds at most 65,535 bytes")
	}
	b = le.AppendUint16(le.AppendUint16(b, rec.Type), uint16(len(rec.Data)))
	return append(b, rec.Data...), nil
}
