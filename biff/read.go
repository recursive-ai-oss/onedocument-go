package biff

import (
	"bytes"
	"context"
	"io"
	"os"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/binarycrypt"
	"recursiveai.org/go/onedocument/internal/bridge"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/limits"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/spreadsheet"
)

type config struct {
	lim         diag.Limits
	password    string
	passwordSet bool
	encryption  []officecrypt.Option
	stop        *stop.Check // of a read under a context
}

// Option configures reading and writing.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword gives the password of an encrypted workbook; without one, the
// password Excel uses by itself is tried. A workbook opened with a password
// keeps it: [Write] and saves in other formats encrypt with it. Given to
// [Write], it is the password to encrypt with instead, and an empty one writes
// the file unencrypted.
func WithPassword(password string) Option {
	return option(func(c *config) { c.password, c.passwordSet = password, true })
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

// Read reads a binary workbook of BIFF2 to BIFF8 of the given size: a
// compound file, or the bare stream of the versions before Excel 5. The
// workbook is held in memory and is used like any other; saving it through
// package spreadsheet writes it as Office Open XML. Opening does not
// recalculate.
//
// Text boxes, shapes with preset outlines and groups of them are read into the
// drawing of their sheet. Lines, WordArt, form controls and macros assigned to
// shapes are left out and reported with the cell they start at.
//
// The report lists what the workbook does not hold of the file, such as charts
// and macros. Damaged content is left out and recorded in the workbook's
// defects. A file that is no binary workbook is an error matching
// [diag.ErrFormat]; a wrong password matches [diag.ErrPassword].
func Read(r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	if size > c.lim.MaxTotalSize {
		return nil, nil, limits.Exceeded("MaxTotalSize", c.lim.MaxTotalSize, diag.Location{})
	}
	src, err := load(r, size, c)
	if err != nil {
		return stop.Result[*spreadsheet.Workbook](c.stop, nil, nil, err)
	}
	wb, loss, err := src.workbook()
	return stop.Result(c.stop, wb, loss, err)
}

// ReadBytes is [Read] of a file held in memory.
func ReadBytes(b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of a file.
func ReadFile(path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	return ReadContext(ctx, f, info.Size(), opts...)
}

func formatError(code, message string) error {
	return diag.NewError(diag.ErrFormat, code, diag.Location{}, message)
}

// source is the workbook stream of a file and what comes with it.
type source struct {
	sealed    bool // the stream was encrypted
	cfg       config
	stream    []byte
	file      *cfbio.Reader // nil for a bare stream
	raw       io.ReaderAt   // the compound file, of size bytes
	size      int64
	version   int // 2, 3, 4, 5 or 8
	substream int // the type the first BOF names
	cipher    binarycrypt.RecordCipher
	defects   []diag.Defect
}

var compoundSignature = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

func load(r io.ReaderAt, size int64, c config) (*source, error) {
	src := &source{cfg: c}
	var head [8]byte
	if n, err := r.ReadAt(head[:], 0); n < len(head) && err != io.EOF {
		return nil, err
	}
	if bytes.Equal(head[:], compoundSignature) {
		f, err := cfbio.NewReader(r, size, c.lim)
		if err != nil {
			return nil, err
		}
		src.file, src.defects = f, f.Defects()
		src.raw, src.size = r, size
		name := ""
		for _, n := range []string{"Workbook", "Book"} {
			if e, ok := f.Stat(n); ok && !e.Storage {
				name = n
				break
			}
		}
		if name == "" {
			return nil, formatError("xls.no-workbook", "the compound file holds no workbook stream")
		}
		stream, err := f.Open(name)
		if err != nil {
			return nil, err
		}
		if stream.Size() > c.lim.MaxPartSize {
			return nil, limits.Exceeded("MaxPartSize", c.lim.MaxPartSize, diag.Location{Part: name})
		}
		if src.stream, err = f.ReadFile(name); err != nil {
			return nil, err
		}
	} else {
		if size > c.lim.MaxPartSize {
			return nil, limits.Exceeded("MaxPartSize", c.lim.MaxPartSize, diag.Location{})
		}
		src.stream = make([]byte, max(size, 0))
		if n, err := r.ReadAt(src.stream, 0); n < len(src.stream) {
			return nil, err
		}
	}
	if err := src.bounded(); err != nil {
		return nil, err
	}
	return src, src.start()
}

// bounded holds the records of the stream to the limits, before anything is
// made from them.
func (src *source) bounded() error {
	c, lim := cursor{b: src.stream}, src.cfg.lim
	for n := 1; ; n++ {
		r, ok := c.one()
		if !ok {
			return nil
		}
		if err := recordLimit(lim, n, len(r.data)); err != nil {
			return err
		}
	}
}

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

// bof reports the version and substream type of a BOF record.
func bof(typ uint16, data []byte) (version, substream int, ok bool) {
	if len(data) < 4 {
		return 0, 0, false
	}
	switch typ {
	case recBOF2:
		version = 2
	case recBOF3:
		version = 3
	case recBOF4:
		version = 4
	case recBOF:
		switch v := le.Uint16(data); {
		case v == 0x0600:
			version = 8
		case v == 0x0200:
			version = 2
		case v == 0x0300:
			version = 3
		case v == 0x0400:
			version = 4
		default:
			version = 5
		}
	default:
		return 0, 0, false
	}
	return version, int(le.Uint16(data[2:])), true
}

// start checks the first record and decrypts the stream.
func (src *source) start() error {
	c := cursor{b: src.stream}
	first, ok := c.next()
	if ok {
		src.version, src.substream, ok = bof(first.typ, first.data)
	}
	if !ok {
		return formatError("xls.no-bof", "not a binary workbook")
	}
	// A FilePass record stands among the first records ([MS-XLS] 2.4.117).
	for range 16 {
		r, ok := c.next()
		if !ok || r.typ == recEOF {
			return nil
		}
		if r.typ != recFilePass {
			continue
		}
		cipher, err := binarycrypt.ParseFilePass(r.data, src.cfg.password)
		if err != nil {
			return err
		}
		src.cipher = cipher
		src.sealed = true
		src.stream = bytes.Clone(src.stream)
		c.b = src.stream
		for {
			offset := c.pos
			r, ok := c.one()
			if !ok {
				return nil
			}
			cipher.DecryptRecord(r.typ, int64(offset), r.data)
		}
	}
	return nil
}

// rec is a record with the Continue records that follow it.
type rec struct {
	typ       uint16
	offset    int
	data      []byte
	continued [][]byte
}

func (r rec) fields() fields { return fields{b: r.data, next: r.continued} }

type cursor struct {
	b    []byte
	pos  int
	stop *stop.Check // nil where the records are only looked at
}

// one returns the next record by itself. It is false at the end of the stream
// and where the stream ends inside a record.
func (c *cursor) one() (rec, bool) {
	if c.pos < 0 || len(c.b)-c.pos < 4 {
		return rec{}, false
	}
	n := int(le.Uint16(c.b[c.pos+2:]))
	if n > len(c.b)-c.pos-4 {
		return rec{}, false
	}
	r := rec{typ: le.Uint16(c.b[c.pos:]), offset: c.pos, data: c.b[c.pos+4 : c.pos+4+n : c.pos+4+n]}
	c.pos += 4 + n
	return r, true
}

// next returns the next record with its continuations.
func (c *cursor) next() (rec, bool) {
	if c.stop.Stopped() {
		return rec{}, false
	}
	r, ok := c.one()
	if !ok {
		return r, false
	}
	for len(c.b)-c.pos >= 4 {
		if typ := le.Uint16(c.b[c.pos:]); typ != recContinue {
			break
		}
		more, ok := c.one()
		if !ok {
			break
		}
		r.continued = append(r.continued, more.data)
	}
	return r, true
}

// parseSheets has the workbook read every sheet from its part, for the test
// that compares the two ways.
var parseSheets bool

// workbook builds the workbook of the stream.
func (src *source) workbook() (*spreadsheet.Workbook, *diag.LossReport, error) {
	b := newBook(src)
	if err := b.read(); err != nil {
		return nil, nil, err
	}
	objects, err := b.readObjects()
	if err != nil {
		return nil, nil, err
	}
	pkg, err := b.build()
	if err != nil {
		return nil, nil, err
	}
	wb, err := bridge.Open(pkg, b.lim, b.defects)
	if err != nil {
		return nil, nil, err
	}
	w := wb.(*spreadsheet.Workbook)
	for _, s := range b.sheets {
		if s.ahead != nil && s.part != nil && !parseSheets {
			bridge.SetPreload(w, s.part, s.ahead, s.rowsFrom, s.rowsTo)
		}
		s.ahead = nil
	}
	if err := addObjects(w, objects); err != nil {
		return nil, nil, err
	}
	if err := b.properties(w); err != nil {
		return nil, nil, err
	}
	if src.sealed && src.cfg.password != "" {
		w.SetEncryption(officecrypt.NewProtection(src.cfg.password))
	}
	return w, b.loss, nil
}
