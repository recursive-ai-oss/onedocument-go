// Package zipio is the one place that knows how ZIP containers are read and
// written. Everything above it sees entries and headers, so the underlying
// implementation can be replaced without touching them.
//
// The layout of a ZIP file is described in PKWARE's APPNOTE.TXT.
package zipio

// Raw copies and reproducible headers need the DOS date and time fields and the
// 32-bit sizes of zip.FileHeader, which are deprecated for ordinary writing.
//lint:file-ignore SA1019 see above

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"slices"
	"sync"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

// Compression methods (APPNOTE 4.4.5).
const (
	Store   uint16 = 0
	Deflate uint16 = 8
)

const (
	flagEncrypted  = 0x1
	flagDescriptor = 0x8
	flagUTF8       = 0x800

	version20 = 20       // the version needed to extract Deflate (APPNOTE 4.4.3.2)
	dosEpoch  = 1<<5 | 1 // 1980-01-01, the date used when none is given

	ratioFloor = 32 << 20 // the expansion ratio is not judged below this size
)

// Header describes one entry.
type Header struct {
	// Name and Comment are the stored bytes; Flags says whether they are UTF-8.
	Name, Comment  string
	Extra          []byte
	Method, Flags  uint16
	CRC32          uint32
	CompressedSize uint64
	Size           uint64
	VersionNeeded  uint16
	CreatorVersion uint16
	DOSDate        uint16
	DOSTime        uint16
	ExternalAttrs  uint32
}

// Entry is one entry of an archive that is being read.
type Entry struct {
	Header
	raw func() (io.Reader, error)
	lim diag.Limits
}

// Reader reads an archive. Its entries may be read concurrently.
type Reader struct {
	entries []*Entry
	comment string
	damage  []diag.Defect
}

// Entries returns the entries in directory order, duplicates included.
func (r *Reader) Entries() []*Entry { return r.entries }

// Comment returns the archive comment.
func (r *Reader) Comment() string { return r.comment }

// Damage lists what had to be recovered; it is empty for a sound archive.
func (r *Reader) Damage() []diag.Defect { return r.damage }

// ioError marks a failure of the caller's io.ReaderAt, which is passed through
// unchanged and is not damage in the archive.
type ioError struct{ err error }

func (e *ioError) Error() string { return e.err.Error() }
func (e *ioError) Unwrap() error { return e.err }

type source struct{ r io.ReaderAt }

func (s source) ReadAt(p []byte, off int64) (int, error) {
	n, err := s.r.ReadAt(p, off)
	if err != nil && err != io.EOF {
		err = &ioError{err}
	}
	return n, err
}

// wrap turns an error met while reading name into the module's error types.
func wrap(err error, name string) error {
	var io_ *ioError
	if errors.As(err, &io_) {
		return io_.err
	}
	var le *diag.LimitError
	var de *diag.Error
	if errors.As(err, &le) || errors.As(err, &de) {
		return err
	}
	e := diag.NewError(diag.ErrFormat, "packaging.damaged", diag.Location{Part: name}, "the zip container is damaged")
	e.Err = err
	return e
}

func limit(name string, max int64, entry string) error {
	return &diag.LimitError{Limit: name, Max: max, Location: diag.Location{Part: entry}}
}

// NewReader reads the directory of an archive. When the directory cannot be
// used the local file headers are scanned instead, and what that found wrong is
// returned by Damage.
func NewReader(r io.ReaderAt, size int64, lim diag.Limits) (*Reader, error) {
	lim = lim.WithDefaults()
	src := source{r}
	if err := countEntries(src, size, lim.MaxParts); err != nil {
		return nil, wrap(err, "")
	}
	out := &Reader{}
	zr, err := zip.NewReader(src, size)
	if err != nil && !(zr != nil && errors.Is(err, zip.ErrInsecurePath)) {
		var io_ *ioError
		if errors.As(err, &io_) {
			return nil, io_.err
		}
		out, rerr := recoverEntries(src, size, lim)
		var le *diag.LimitError
		if errors.As(rerr, &le) {
			return nil, rerr
		}
		if rerr != nil {
			return nil, wrap(err, "")
		}
		return out, out.check(size, lim)
	}
	out.comment = zr.Comment
	out.entries = make([]*Entry, len(zr.File))
	for i, f := range zr.File {
		out.entries[i] = &Entry{
			Header: Header{
				Name: f.Name, Comment: f.Comment, Extra: f.Extra, Method: f.Method, Flags: f.Flags,
				CRC32: f.CRC32, CompressedSize: f.CompressedSize64, Size: f.UncompressedSize64,
				VersionNeeded: f.ReaderVersion, CreatorVersion: f.CreatorVersion,
				DOSDate: f.ModifiedDate, DOSTime: f.ModifiedTime, ExternalAttrs: f.ExternalAttrs,
			},
			raw: f.OpenRaw,
			lim: lim,
		}
	}
	return out, out.check(size, lim)
}

// check applies the limits to the sizes the directory declares. Reading an
// entry never yields more than it declares, so these bound what can be read.
func (r *Reader) check(size int64, lim diag.Limits) error {
	if len(r.entries) > lim.MaxParts {
		return limit("MaxParts", int64(lim.MaxParts), "")
	}
	var total, packed uint64
	for _, e := range r.entries {
		if e.Size > uint64(lim.MaxTotalSize)-total {
			return limit("MaxTotalSize", lim.MaxTotalSize, e.Name)
		}
		total += e.Size
		packed += min(e.CompressedSize, uint64(size))
		if e.Size > ratioFloor && e.Size/max(e.CompressedSize, 1) > uint64(lim.MaxExpansionRatio) {
			return limit("MaxExpansionRatio", lim.MaxExpansionRatio, e.Name)
		}
	}
	// Entries may share data, so the file itself bounds the compressed size.
	if total > ratioFloor && total/max(min(packed, uint64(size)), 1) > uint64(lim.MaxExpansionRatio) {
		return limit("MaxExpansionRatio", lim.MaxExpansionRatio, "")
	}
	return nil
}

// countEntries walks the central directory before anything is allocated for it,
// so that an archive with too many entries is refused cheaply.
func countEntries(r io.ReaderAt, size int64, maxParts int) error {
	const headerLen, endLen, locatorLen = 46, 22, 20
	if size/headerLen <= int64(maxParts) {
		return nil // too small to hold more
	}
	tail := make([]byte, min(size, endLen+0xFFFF))
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil && err != io.EOF {
		return err
	}
	i := len(tail) - endLen
	for ; i >= 0; i-- {
		if string(tail[i:i+4]) == "PK\x05\x06" {
			break
		}
	}
	if i < 0 {
		return nil // no directory: opening fails and recovery counts for itself
	}
	end := size - int64(len(tail)) + int64(i)
	dirSize := int64(binary.LittleEndian.Uint32(tail[i+12:]))
	if end >= locatorLen { // ZIP64 (APPNOTE 4.3.14, 4.3.15)
		var loc [locatorLen]byte
		if _, err := r.ReadAt(loc[:], end-locatorLen); err == nil && string(loc[:4]) == "PK\x06\x07" {
			var rec [56]byte
			off := int64(binary.LittleEndian.Uint64(loc[8:]))
			if off >= 0 && off <= size-56 {
				if _, err := r.ReadAt(rec[:], off); err == nil && string(rec[:4]) == "PK\x06\x06" {
					end, dirSize = off, int64(binary.LittleEndian.Uint64(rec[40:]))
				}
			}
		}
	}
	if dirSize < 0 || dirSize > end {
		return nil
	}
	pos := end - dirSize
	var h [headerLen]byte
	for n := 0; pos <= size-headerLen; n++ {
		if _, err := r.ReadAt(h[:], pos); err != nil && err != io.EOF {
			return err
		}
		if string(h[:4]) != "PK\x01\x02" {
			break
		}
		if n >= maxParts {
			return limit("MaxParts", int64(maxParts), "")
		}
		le := binary.LittleEndian
		pos += headerLen + int64(le.Uint16(h[28:])) + int64(le.Uint16(h[30:])) + int64(le.Uint16(h[32:]))
	}
	return nil
}

// OpenRaw returns the entry's stored, still compressed, bytes.
func (e *Entry) OpenRaw() (io.Reader, error) {
	r, err := e.raw()
	if err != nil {
		return nil, wrap(err, e.Name)
	}
	return r, nil
}

var inflaters sync.Pool // of io.ReadCloser implementing flate.Resetter

// Open returns a reader of the entry's content. It never yields more than
// Size bytes, and fails at the end if the size or CRC-32 does not match.
func (e *Entry) Open() (io.ReadCloser, error) {
	if e.Flags&flagEncrypted != 0 {
		return nil, diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: e.Name}, "encrypted zip entries are not supported")
	}
	raw, err := e.OpenRaw()
	if err != nil {
		return nil, err
	}
	c := &checked{e: e, r: raw, sum: crc32.NewIEEE()}
	switch e.Method {
	case Store:
	case Deflate:
		if f, ok := inflaters.Get().(io.ReadCloser); ok {
			if err := f.(flate.Resetter).Reset(raw, nil); err != nil {
				return nil, wrap(err, e.Name)
			}
			c.inflater = f
		} else {
			c.inflater = flate.NewReader(raw)
		}
		c.r = c.inflater
	default:
		return nil, diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: e.Name}, "unsupported zip compression method")
	}
	return c, nil
}

type checked struct {
	e        *Entry
	r        io.Reader
	inflater io.ReadCloser
	sum      hash.Hash32
	n        uint64
	err      error
}

func (c *checked) Read(p []byte) (int, error) {
	if c.err != nil {
		return 0, c.err
	}
	n, err := c.r.Read(p)
	c.n += uint64(n)
	c.sum.Write(p[:n])
	switch {
	case c.n > c.e.Size:
		n -= int(min(uint64(n), c.n-c.e.Size))
		err = wrap(errors.New("entry is longer than its declared size"), c.e.Name)
	case err == io.EOF && c.n != c.e.Size:
		err = wrap(io.ErrUnexpectedEOF, c.e.Name)
	case err == io.EOF && c.sum.Sum32() != c.e.CRC32:
		err = wrap(zip.ErrChecksum, c.e.Name)
	case err != nil && err != io.EOF:
		err = wrap(err, c.e.Name)
	}
	c.err = err
	return n, err
}

func (c *checked) Close() error {
	if c.inflater != nil {
		inflaters.Put(c.inflater)
		c.inflater = nil
		c.err = errors.New("zipio: read after close")
	}
	return nil
}

// ReadAll returns the whole content of the entry, which must not exceed the
// MaxPartSize limit.
func (e *Entry) ReadAll() ([]byte, error) {
	if e.Size > uint64(e.lim.MaxPartSize) {
		return nil, limit("MaxPartSize", e.lim.MaxPartSize, e.Name)
	}
	r, err := e.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	// A size that the compressed data makes implausible is not allocated up
	// front: the buffer grows as the content really arrives.
	want := int(e.Size)
	if want > 16<<20 && uint64(want)/20 > e.CompressedSize {
		want = 16 << 20
	}
	buf := make([]byte, 0, want+1) // room to see the end without growing
	for {
		if len(buf) == cap(buf) {
			buf = slices.Grow(buf, len(buf)/2+512)
		}
		n, err := r.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// Writer writes an archive. Entries appear in the order they are added.
type Writer struct{ zw *zip.Writer }

// NewWriter returns a Writer on w.
func NewWriter(w io.Writer) *Writer { return &Writer{zw: zip.NewWriter(w)} }

// SetComment sets the archive comment.
func (w *Writer) SetComment(c string) error {
	if c == "" {
		return nil
	}
	return w.zw.SetComment(c)
}

// Close writes the central directory. It does not close the underlying writer.
func (w *Writer) Close() error { return w.zw.Close() }

func (h *Header) fill() zip.FileHeader {
	f := zip.FileHeader{
		Name: h.Name, Comment: h.Comment, Extra: slices.Clone(h.Extra), Method: h.Method, Flags: h.Flags,
		CRC32: h.CRC32, CompressedSize64: h.CompressedSize, UncompressedSize64: h.Size,
		CompressedSize: uint32(min(h.CompressedSize, 0xFFFFFFFF)), UncompressedSize: uint32(min(h.Size, 0xFFFFFFFF)),
		ReaderVersion: h.VersionNeeded, CreatorVersion: h.CreatorVersion,
		ModifiedDate: h.DOSDate, ModifiedTime: h.DOSTime, ExternalAttrs: h.ExternalAttrs,
	}
	if f.ReaderVersion == 0 {
		f.ReaderVersion = version20
	}
	if f.CreatorVersion == 0 {
		f.CreatorVersion = version20
	}
	if f.ModifiedDate == 0 {
		f.ModifiedDate = dosEpoch
	}
	if nonASCII(f.Name+f.Comment) && utf8.ValidString(f.Name) && utf8.ValidString(f.Comment) {
		f.Flags |= flagUTF8
	}
	return f
}

func nonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return true
		}
	}
	return false
}

var deflaters sync.Pool // of *flate.Writer

// Add writes a whole entry with its sizes and CRC-32 in the local header, so
// without a data descriptor. h gives the name, method and optional metadata;
// the sizes and CRC-32 are computed.
func (w *Writer) Add(h Header, data []byte) error {
	h.CRC32, h.CompressedSize = 0, 0
	f := h.fill()
	f.Flags &^= flagDescriptor
	packed := data
	switch h.Method {
	case Store:
	case Deflate:
		var buf bytes.Buffer
		fw, _ := deflaters.Get().(*flate.Writer)
		if fw == nil {
			fw, _ = flate.NewWriter(&buf, flate.DefaultCompression)
		} else {
			fw.Reset(&buf)
		}
		if _, err := fw.Write(data); err != nil {
			return err
		}
		if err := fw.Close(); err != nil {
			return err
		}
		fw.Reset(io.Discard)
		deflaters.Put(fw)
		packed = buf.Bytes()
	default:
		return diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: h.Name}, "unsupported zip compression method")
	}
	f.CRC32 = crc32.ChecksumIEEE(data)
	f.UncompressedSize64, f.CompressedSize64 = uint64(len(data)), uint64(len(packed))
	f.UncompressedSize = uint32(min(f.UncompressedSize64, 0xFFFFFFFF))
	f.CompressedSize = uint32(min(f.CompressedSize64, 0xFFFFFFFF))
	dst, err := w.zw.CreateRaw(&f)
	if err != nil {
		return err
	}
	_, err = dst.Write(packed)
	return err
}

// Create starts an entry whose content is streamed, so its sizes follow it in a
// data descriptor and the version needed is 2.0. The content ends at Close,
// which must be called before the next entry is added.
func (w *Writer) Create(h Header) (io.WriteCloser, error) {
	h.CRC32, h.CompressedSize, h.Size = 0, 0, 0
	f := h.fill()
	dst, err := w.zw.CreateHeader(&f)
	if err != nil {
		return nil, err
	}
	return nopCloser{dst}, nil
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// Copy writes an entry of another archive with its compressed bytes unchanged.
func (w *Writer) Copy(e *Entry) error {
	raw, err := e.OpenRaw()
	if err != nil {
		return err
	}
	f := e.Header.fill()
	f.Flags = e.Flags
	f.Extra = dropZip64Extra(f.Extra)
	dst, err := w.zw.CreateRaw(&f)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, raw)
	if err != nil {
		return wrap(err, e.Name)
	}
	if uint64(n) != e.CompressedSize {
		return wrap(io.ErrUnexpectedEOF, e.Name)
	}
	return nil
}

// dropZip64Extra removes the ZIP64 field (APPNOTE 4.5.3), which the writer adds
// again itself when it is needed.
func dropZip64Extra(x []byte) []byte {
	for i := 0; i+4 <= len(x); {
		n := 4 + int(binary.LittleEndian.Uint16(x[i+2:]))
		if i+n > len(x) {
			break
		}
		if binary.LittleEndian.Uint16(x[i:]) == 1 {
			x = slices.Delete(x, i, i+n)
			continue
		}
		i += n
	}
	return x
}
