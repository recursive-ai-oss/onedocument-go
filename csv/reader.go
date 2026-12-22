package csv

import (
	"bytes"
	"io"
	"iter"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
)

const (
	bufferSize    = 128 << 10
	detectChars   = 32768
	detectRecords = 20
	maxDefects    = 1000
)

// Reader reads delimited text one record at a time. After [Reader.Next] the
// fields of the record are read from the Reader; they are overwritten by the
// next call. Reading allocates nothing per field once the buffers have grown to
// the largest record, and holds no more than that record.
type Reader struct {
	cfg     config
	src     io.Reader
	d       *decoder
	buf     []byte
	pos, n  int
	eof     bool
	started bool
	err     error
	delim   []byte
	quote   []byte
	special [256]bool // bytes that may end an unquoted run

	rec    []byte // the fields of the record, one after the other
	ends   []int
	quoted []bool
	blank  bool
	offset int64 // of the record, in characters
	chars  int64 // characters consumed
	number int
	first  int // the number of fields of the first record

	defects  []diag.Defect
	reported bool // csv.encoding-invalid
}

// NewReader returns a Reader of r. Nothing is read until the first call. When
// r is an [io.ReadSeeker] and no encoding is given, the whole of it is checked
// for being UTF-8; otherwise only its first 32 KiB are.
func NewReader(r io.Reader, opts ...Option) *Reader {
	return &Reader{cfg: newConfig(opts), src: r}
}

func (r *Reader) defect(code string, offset int64, msg string) {
	if len(r.defects) < maxDefects {
		r.defects = append(r.defects, diag.Defect{Code: code, Severity: diag.Repaired, Message: msg,
			Location: diag.Location{Offset: offset, HasOffset: offset >= 0}})
	}
}

// Defects returns what has been repaired so far. Offsets count characters from
// the start of the text.
func (r *Reader) Defects() []diag.Defect { return r.defects }

// Err returns the error that ended reading, or nil at the end of the input.
func (r *Reader) Err() error {
	if r.err == io.EOF {
		return nil
	}
	return r.err
}

// fill makes at least k bytes available after pos, unless the input ends.
func (r *Reader) fill(k int) bool {
	for r.n-r.pos < k && !r.eof {
		if r.pos > 0 {
			r.n = copy(r.buf, r.buf[r.pos:r.n])
			r.pos = 0
		}
		n, err := r.d.Read(r.buf[r.n:])
		r.n += n
		if err != nil {
			r.eof = true
			if err != io.EOF {
				r.err = err
			}
		}
	}
	return r.n-r.pos >= k
}

func (r *Reader) advance(k int) {
	for _, c := range r.buf[r.pos : r.pos+k] {
		if c&0xC0 != 0x80 {
			r.chars++
		}
	}
	r.pos += k
}

// at reports whether the input continues with tok.
func (r *Reader) at(tok []byte) bool {
	return r.fill(len(tok)) && bytes.Equal(r.buf[r.pos:r.pos+len(tok)], tok)
}

func (r *Reader) start() {
	r.started = true
	if r.err = r.cfg.check(); r.err != nil {
		return
	}
	d, assumed, err := open(r.src, r.cfg.encoding)
	if err != nil {
		r.err = err
		return
	}
	r.d = d
	if assumed {
		r.defect("csv.encoding-assumed", -1, "not UTF-8 and without a byte-order mark; read as Windows-1252")
	}
	r.buf = make([]byte, bufferSize)
	r.quote = utf8.AppendRune(nil, r.cfg.quote)
	r.fill(bufferSize)
	delim := r.cfg.delimiter
	// Excel's "sep=X" first line names the delimiter and is not data.
	head := r.buf[r.pos:r.n]
	if delim == 0 && bytes.HasPrefix(head, []byte("sep=")) {
		c, size := utf8.DecodeRune(head[4:])
		rest := head[4+size:]
		if size > 0 && c != r.cfg.quote && c != '\r' && c != '\n' && (len(rest) == 0 || rest[0] == '\r' || rest[0] == '\n') {
			delim = c
			r.advance(4 + size)
			r.lineEnd()
		}
	}
	if delim == 0 {
		delim = detect(r.buf[r.pos:r.n], r.quote, r.eof)
	}
	r.delim = utf8.AppendRune(nil, delim)
	r.special['\r'], r.special['\n'], r.special[r.delim[0]] = true, true, true
}

// detect chooses the delimiter: the first of tab, semicolon, comma and pipe
// that splits each of the first records into the same number of fields, more
// than one; else the one that occurs most; else comma.
func detect(text, quote []byte, whole bool) rune {
	n, chars := 0, 0
	for n < len(text) && chars < detectChars {
		_, size := utf8.DecodeRune(text[n:])
		n += size
		chars++
	}
	if n < len(text) {
		whole = false
	}
	text = text[:n]
	best, most := ',', 0
	for _, d := range []byte{'\t', ';', ',', '|'} {
		records, fields, width, total := 0, 1, 0, 0
		consistent, open, start := true, false, true
		end := func() {
			if records == 0 {
				width = fields
			} else if fields != width {
				consistent = false
			}
			records++
		}
		empty := true
		for i := 0; i < len(text) && records < detectRecords; i++ {
			c := text[i]
			if open {
				if c == quote[0] && bytes.HasPrefix(text[i:], quote) {
					i += len(quote) - 1
					if bytes.HasPrefix(text[i+1:], quote) {
						i += len(quote)
					} else {
						open = false
					}
				}
				continue
			}
			switch {
			case start && c == quote[0] && bytes.HasPrefix(text[i:], quote):
				open, start, empty = true, false, false
				i += len(quote) - 1
				continue
			case c == d:
				fields++
				total++
				start, empty = true, false
				continue
			case c == '\r' || c == '\n':
				if !empty {
					end()
				}
				if c == '\r' && i+1 < len(text) && text[i+1] == '\n' {
					i++
				}
				fields, start, empty = 1, true, true
				continue
			}
			start, empty = false, false
		}
		// A last record cut off by the sample says nothing.
		if !empty && records < detectRecords && (whole || records == 0) {
			end()
		}
		if consistent && records > 0 && width > 1 {
			return rune(d)
		}
		if total > most {
			best, most = rune(d), total
		}
	}
	return best
}

// Delimiter returns the delimiter given or detected. It reads the start of the
// input if nothing has been read.
func (r *Reader) Delimiter() rune {
	if !r.started {
		r.start()
	}
	c, _ := utf8.DecodeRune(r.delim)
	return c
}

// lineEnd consumes a line ending, if one is next.
func (r *Reader) lineEnd() bool {
	if !r.fill(1) {
		return false
	}
	switch r.buf[r.pos] {
	case '\n':
		r.advance(1)
		return true
	case '\r':
		r.advance(1)
		if r.fill(1) && r.buf[r.pos] == '\n' {
			r.advance(1)
		}
		return true
	}
	return false
}

func (r *Reader) take(b []byte) bool {
	if len(r.rec)+len(b)+8*len(r.ends) > r.cfg.maxRecord {
		r.err = limits.Exceeded("MaxRecordSize", int64(r.cfg.maxRecord), diag.Location{Offset: r.offset, HasOffset: true})
		return false
	}
	r.rec = append(r.rec, b...)
	return true
}

// Next reads the next record. It returns false at the end of the input or
// after an error, which [Reader.Err] reports.
func (r *Reader) Next() bool {
	if !r.started {
		r.start()
	}
	for {
		if r.err != nil || !r.fill(1) || r.err != nil {
			r.rec, r.ends, r.quoted = r.rec[:0], r.ends[:0], r.quoted[:0]
			return false
		}
		if !r.record() {
			r.rec, r.ends, r.quoted = r.rec[:0], r.ends[:0], r.quoted[:0]
			return false
		}
		if r.d.invalid && !r.reported {
			r.reported = true
			r.defect("csv.encoding-invalid", -1, "bytes that are not valid in the encoding were replaced")
		}
		if r.blank && r.cfg.skipBlank {
			continue
		}
		if r.number++; r.number == 1 {
			r.first = len(r.ends)
		} else if len(r.ends) != r.first {
			r.defect("csv.ragged-record", r.offset, "the record has not the number of fields of the first")
		}
		return true
	}
}

func (r *Reader) record() bool {
	r.rec, r.ends, r.quoted = r.rec[:0], r.ends[:0], r.quoted[:0]
	r.offset = r.chars
	for {
		quoted := r.at(r.quote)
		if quoted {
			r.advance(len(r.quote))
			if !r.quotedText() {
				return false
			}
		}
		stray := false
		for {
			if !r.fill(len(r.delim)) && !r.fill(1) {
				break
			}
			i := r.pos
			for i < r.n && !r.special[r.buf[i]] {
				i++
			}
			if i > r.pos {
				stray = true
				if !r.take(r.buf[r.pos:i]) {
					return false
				}
				r.advance(i - r.pos)
				continue
			}
			c := r.buf[r.pos]
			if c == '\r' || c == '\n' || r.at(r.delim) {
				break
			}
			// The first byte of a delimiter of several, not followed by the rest.
			stray = true
			if !r.take(r.buf[r.pos : r.pos+1]) {
				return false
			}
			r.advance(1)
		}
		if quoted && stray {
			r.defect("csv.stray-quote", r.offset, "text follows the closing quote of a field")
		}
		r.ends = append(r.ends, len(r.rec))
		r.quoted = append(r.quoted, quoted)
		if !r.take(nil) {
			return false
		}
		if r.at(r.delim) {
			r.advance(len(r.delim))
			continue
		}
		r.lineEnd()
		r.blank = len(r.ends) == 1 && len(r.rec) == 0 && !quoted
		return r.err == nil
	}
}

// quotedText reads to the closing quote; a doubled quote is one.
func (r *Reader) quotedText() bool {
	for {
		if !r.fill(1) {
			r.defect("csv.quote-unterminated", r.offset, "a quoted field is open at the end of the input")
			return r.err == nil
		}
		i := bytes.IndexByte(r.buf[r.pos:r.n], r.quote[0])
		if i < 0 {
			i = r.n - r.pos
		}
		if i > 0 {
			if !r.take(r.buf[r.pos : r.pos+i]) {
				return false
			}
			r.advance(i)
			continue
		}
		if !r.at(r.quote) {
			if !r.take(r.buf[r.pos : r.pos+1]) {
				return false
			}
			r.advance(1)
			continue
		}
		r.advance(len(r.quote))
		if !r.at(r.quote) {
			return true
		}
		if !r.take(r.quote) {
			return false
		}
		r.advance(len(r.quote))
	}
}

// Len returns the number of fields of the record.
func (r *Reader) Len() int { return len(r.ends) }

// Field returns field i, from 0, without its quotes. The bytes are valid until
// the next call of Next. A field that is not there is empty.
func (r *Reader) Field(i int) []byte {
	if i < 0 || i >= len(r.ends) {
		return nil
	}
	from := 0
	if i > 0 {
		from = r.ends[i-1]
	}
	return r.rec[from:r.ends[i]]
}

// Record returns the fields of the record as strings of their own.
func (r *Reader) Record() []string {
	all := string(r.rec)
	out := make([]string, len(r.ends))
	from := 0
	for i, end := range r.ends {
		out[i] = all[from:end]
		from = end
	}
	return out
}

// Quoted reports whether field i was written in quotes.
func (r *Reader) Quoted(i int) bool { return i >= 0 && i < len(r.quoted) && r.quoted[i] }

// Blank reports whether the record is an empty line.
func (r *Reader) Blank() bool { return len(r.ends) > 0 && r.blank }

// Offset returns where the record starts, in characters from the start of the
// text, after any byte-order mark.
func (r *Reader) Offset() int64 { return r.offset }

// Records iterates over the remaining records, each a new slice. An error is
// yielded once, with a nil record, and ends the iteration.
func (r *Reader) Records() iter.Seq2[[]string, error] {
	return func(yield func([]string, error) bool) {
		for r.Next() {
			if !yield(r.Record(), nil) {
				return
			}
		}
		if err := r.Err(); err != nil {
			yield(nil, err)
		}
	}
}
