package biff

import (
	"bytes"
	"context"
	"io"
	"math"
	"unicode/utf16"

	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/stop"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Write stores a workbook as BIFF8, the format of Excel 97 to 2003. With
// [WithPassword] the file is encrypted.
//
// Pictures, notes, text boxes, shapes with preset outlines and groups of them
// are written, with the formatting of their text, their fill, outline, links
// and linked cells. Lines, charts and macros assigned to shapes are reported as
// lost, with the cell the object starts at.
//
// The report lists what the format cannot hold, such as rows past 65,536,
// columns past IV, LET and colours beyond the 56 of the palette. Tables are
// written with their style, header and totals rows; a structured reference,
// for which the format has no token, is written as the cells it names. A formula that cannot be written as tokens leaves its cell with the
// cached value and is reported as "xls.formula".
func Write(w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	return WriteContext(context.Background(), w, wb, opts...)
}

// WriteContext is [Write], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func WriteContext(ctx context.Context, w io.Writer, wb *spreadsheet.Workbook, opts ...Option) (*diag.LossReport, error) {
	check := stop.New(ctx)
	w = atomicfile.Writer(ctx, w)
	c := newConfig(opts)
	c.stop = check
	items, loss, err := build(wb, c)
	if err != nil {
		return nil, err
	}
	if err := check.Err(); err != nil {
		return nil, err
	}
	var file bytes.Buffer
	if err := cfbio.Write(&file, items); err != nil {
		return nil, err
	}
	if p := wb.Encryption(); p != nil && !c.passwordSet {
		if p.Password() == "" {
			return nil, diag.NewError(diag.ErrInvalid, "xls.empty-password", diag.Location{}, "the password is empty")
		}
		c.password, c.encryption = p.Password(), append(p.Options(), c.encryption...)
	}
	if c.password != "" {
		var sealed bytes.Buffer
		o := append([]officecrypt.Option{officecrypt.WithLimits(c.lim)}, c.encryption...)
		if err := officecrypt.EncryptXLS(&sealed, bytes.NewReader(file.Bytes()), int64(file.Len()), c.password, o...); err != nil {
			return nil, err
		}
		file = sealed
	}
	if _, err := w.Write(file.Bytes()); err != nil {
		return nil, err
	}
	return loss, nil
}

// WriteFile is [Write] to a file, through a temporary file that is renamed over
// it.
func WriteFile(name string, wb *spreadsheet.Workbook, opts ...Option) (loss *diag.LossReport, err error) {
	return WriteFileContext(context.Background(), name, wb, opts...)
}

// WriteFileContext is [WriteFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func WriteFileContext(ctx context.Context, name string, wb *spreadsheet.Workbook, opts ...Option) (loss *diag.LossReport, err error) {
	return atomicfile.WriteReportContext(ctx, name, func(w io.Writer) (*diag.LossReport, error) {
		return WriteContext(ctx, w, wb, opts...)
	})
}

// WithEncryption sets how [Write] encrypts a workbook given a password; the
// default is that of [officecrypt.EncryptXLS].
func WithEncryption(opts ...officecrypt.Option) Option {
	return option(func(c *config) { c.encryption = append(c.encryption, opts...) })
}

// body builds the data of one record.
type body []byte

func (b *body) u8(v ...int) {
	for _, x := range v {
		*b = append(*b, byte(x))
	}
}

func (b *body) u16(v ...int) {
	for _, x := range v {
		*b = le.AppendUint16(*b, uint16(x))
	}
}

func (b *body) u32(v ...int) {
	for _, x := range v {
		*b = le.AppendUint32(*b, uint32(x))
	}
}

func (b *body) f64(v ...float64) {
	for _, x := range v {
		*b = le.AppendUint64(*b, math.Float64bits(x))
	}
}

func (b *body) zero(n int) { *b = append(*b, make([]byte, n)...) }

func (b *body) bytes(p []byte) { *b = append(*b, p...) }

// wideChars reports whether characters need two bytes each.
func wideChars(u []uint16) bool {
	for _, c := range u {
		if c > 0xFF {
			return true
		}
	}
	return false
}

// flagged appends the option byte and the characters of a BIFF8 string
// ([MS-XLS] 2.5.296).
func (b *body) flagged(u []uint16) {
	wide := wideChars(u)
	b.u8(boolInt(wide))
	for _, c := range u {
		if wide {
			b.u16(int(c))
		} else {
			b.u8(int(c))
		}
	}
}

// units returns a string as UTF-16, cut to at most n code units.
func units(s string, n int) []uint16 {
	u := utf16.Encode([]rune(s))
	if len(u) > n {
		u = u[:n]
		if n > 0 && utf16.IsSurrogate(rune(u[n-1])) && u[n-1] < 0xDC00 {
			u = u[:n-1]
		}
	}
	return u
}

// long appends an XLUnicodeString: a two-byte count, flags and characters.
func (b *body) long(s string) {
	u := units(s, 0xFFFF)
	b.u16(len(u))
	b.flagged(u)
}

// short appends a ShortXLUnicodeString, whose count is one byte.
func (b *body) short(s string) {
	u := units(s, 0xFF)
	b.u8(len(u))
	b.flagged(u)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// records is a run of records of the workbook stream.
type records []byte

// put appends a record. Data longer than a record holds goes on in Continue
// records, cut anywhere: strings, which may not be, are split by their writers.
func (r *records) put(typ uint16, data []byte) {
	for {
		n := min(len(data), MaxRecordData)
		*r = le.AppendUint16(le.AppendUint16(*r, typ), uint16(n))
		*r = append(*r, data[:n]...)
		if data = data[n:]; len(data) == 0 {
			return
		}
		typ = recContinue
	}
}

func (r *records) word(typ uint16, v ...int) {
	var b body
	b.u16(v...)
	r.put(typ, b)
}
