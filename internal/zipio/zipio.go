// Package zipio is the one place that knows how ZIP containers are read and
// written. Everything above it sees entries and headers, so the underlying
// implementation can be replaced without touching them.
//
// The layout of a ZIP file is described in PKWARE's APPNOTE.TXT.
package zipio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"slices"
	"unicode/utf8"

	"recursiveai.org/go/onearchive/flate"
	"recursiveai.org/go/onearchive/zip"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/limits"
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
	deflation = 6        // the compression level of what is written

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
	z    *zip.Entry // nil for an entry found by scanning
	data []byte     // the stored bytes of such an entry
	lim  diag.Limits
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
	var ze *zip.LimitError
	if errors.As(err, &ze) {
		if ze.Entry != "" {
			name = ze.Entry
		}
		return limit(limitName(ze.Limit), ze.Max, name)
	}
	if errors.Is(err, zip.ErrUnsupported) {
		e := diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: name}, "the zip container uses an unsupported feature")
		e.Err = err
		return e
	}
	e := diag.NewError(diag.ErrFormat, "packaging.damaged", diag.Location{Part: name}, "the zip container is damaged")
	e.Err = err
	return e
}

func limit(name string, max int64, entry string) error {
	return &diag.LimitError{Limit: name, Max: max, Location: diag.Location{Part: entry}}
}

// limitName is the field of diag.Limits behind a limit of the zip reader.
func limitName(name string) string {
	switch name {
	case "MaxEntries", "MaxDirectorySize":
		return "MaxParts"
	case "MaxEntrySize":
		return "MaxPartSize"
	}
	return name
}

// NewReader reads the directory of an archive. When the directory cannot be
// used the local file headers are scanned instead, and what that found wrong is
// returned by Damage.
func NewReader(r io.ReaderAt, size int64, lim diag.Limits) (*Reader, error) {
	lim = lim.WithDefaults()
	src := source{r}
	zr, err := zip.NewReader(src, size,
		// Every limit is set here: a zero field would mean the zip package's
		// own default.
		zip.WithLimits(zip.Limits{
			MaxEntries: int64(lim.MaxParts), MaxTotalSize: lim.MaxTotalSize,
			MaxExpansionRatio: lim.MaxExpansionRatio,
			MaxNameLength:     zip.Unlimited, MaxNameDepth: zip.Unlimited,
		}),
		// Room for long names and extra fields in every record.
		zip.WithMaxDirectorySize(max(128<<20, int64(min(lim.MaxParts, 1<<40))*512)))
	if err != nil {
		var io_ *ioError
		var ze *zip.LimitError
		if errors.As(err, &io_) || errors.As(err, &ze) {
			return nil, wrap(err, "")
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
	out := &Reader{comment: string(zr.RawComment())}
	for f, err := range zr.Entries() {
		if err != nil {
			return nil, wrap(err, "")
		}
		out.entries = append(out.entries, &Entry{
			Header: Header{
				Name: string(f.RawName), Comment: string(f.RawComment), Extra: f.Extra, Method: uint16(f.Method), Flags: f.Flags,
				CRC32: f.CRC32, CompressedSize: uint64(f.CompressedSize), Size: uint64(f.Size),
				VersionNeeded: f.ReaderVersion, CreatorVersion: f.CreatorVersion,
				DOSDate: f.DOSDate, DOSTime: f.DOSTime, ExternalAttrs: f.ExternalAttrs,
			},
			z:   f,
			lim: lim,
		})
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

// OpenRaw returns the entry's stored, still compressed, bytes.
func (e *Entry) OpenRaw() (io.Reader, error) {
	if e.z == nil {
		return bytes.NewReader(e.data), nil
	}
	r, err := e.z.OpenRaw()
	if err != nil {
		return nil, wrap(err, e.Name)
	}
	return r, nil
}

// supported refuses what a package may not use (ECMA-376 Part 2, Annex B).
func (e *Entry) supported() error {
	switch {
	case e.Flags&flagEncrypted != 0:
		return diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: e.Name}, "encrypted zip entries are not supported")
	case e.Method != Store && e.Method != Deflate:
		return diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: e.Name}, "unsupported zip compression method")
	}
	return nil
}

// Open returns a reader of the entry's content. It never yields more than
// Size bytes, and fails at the end if the size or CRC-32 does not match.
func (e *Entry) Open() (io.ReadCloser, error) {
	if err := e.supported(); err != nil {
		return nil, err
	}
	// The declared size bounds what is read, so a streamed part is held to the
	// same limit as one read whole.
	if e.Size > uint64(e.lim.MaxPartSize) {
		return nil, limit("MaxPartSize", e.lim.MaxPartSize, e.Name)
	}
	if e.z != nil {
		r, err := e.z.Open()
		if err != nil {
			return nil, wrap(err, e.Name)
		}
		return &reading{r, e.Name}, nil
	}
	c := &checked{e: e, r: bytes.NewReader(e.data), sum: crc32.NewIEEE()}
	if e.Method == Deflate {
		// The declared size bounds what is read.
		c.r = flate.NewReader(c.r, flate.WithLimits(flate.Limits{MaxTotalSize: flate.Unlimited, MaxExpansionRatio: flate.Unlimited}))
	}
	return io.NopCloser(c), nil
}

// reading gives the errors of an entry's reader the module's types.
type reading struct {
	io.ReadCloser
	name string
}

func (r *reading) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil && err != io.EOF {
		err = wrap(err, r.name)
	}
	return n, err
}

// checked holds an entry found by scanning to its size and CRC-32.
type checked struct {
	e   *Entry
	r   io.Reader
	sum hash.Hash32
	n   uint64
	err error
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

// ReadAll returns the whole content of the entry, which must not exceed the
// MaxPartSize limit.
func (e *Entry) ReadAll() ([]byte, error) {
	if e.Size > uint64(e.lim.MaxPartSize) {
		return nil, limit("MaxPartSize", e.lim.MaxPartSize, e.Name)
	}
	if err := e.supported(); err != nil {
		return nil, err
	}
	if e.z != nil {
		data, err := e.z.Append(nil)
		if err != nil {
			return nil, wrap(err, e.Name)
		}
		if data == nil {
			data = []byte{}
		}
		return data, nil
	}
	r, err := e.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return limits.ReadAll(r, e.lim, diag.Location{Part: e.Name})
}

// Writer writes an archive to a stream. Its output depends only on the calls
// made.
type Writer struct{ zw *zip.Writer }

// NewWriter returns a Writer to w. The entries are written without seeking.
func NewWriter(w io.Writer) *Writer {
	return &Writer{zip.NewWriter(struct{ io.Writer }{w}, zip.WithDataDescriptors(zip.DescriptorAlways))}
}

// SetComment sets the archive comment.
func (w *Writer) SetComment(c string) error { return w.zw.SetComment(c) }

// Close writes the directory. It does not close the underlying writer.
func (w *Writer) Close() error { return w.zw.Close() }

// fill completes a header the way every entry is written.
func (h Header) fill() zip.Header {
	f := zip.Header{
		Name: h.Name, RawName: []byte(h.Name), Comment: h.Comment, RawComment: []byte(h.Comment),
		Extra: h.Extra, Method: zip.Method(h.Method), Flags: h.Flags,
		CRC32: h.CRC32, CompressedSize: int64(h.CompressedSize), Size: int64(h.Size),
		DOSDate: h.DOSDate, DOSTime: h.DOSTime, ExternalAttrs: h.ExternalAttrs,
		ReaderVersion: h.VersionNeeded, CreatorVersion: h.CreatorVersion,
	}
	if f.ReaderVersion == 0 {
		f.ReaderVersion = version20
	}
	// A zero creator version would be replaced by a Unix one with a file mode.
	if f.CreatorVersion == 0 {
		f.CreatorVersion = version20
	}
	if f.DOSDate == 0 {
		f.DOSDate = dosEpoch
	}
	if nonASCII(h.Name+h.Comment) && utf8.ValidString(h.Name) && utf8.ValidString(h.Comment) {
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

// Add writes a whole entry with its sizes and CRC-32 in the local header, so
// without a data descriptor. h gives the name, method and optional metadata;
// the sizes and CRC-32 are computed.
func (w *Writer) Add(h Header, data []byte) error {
	packed := data
	switch h.Method {
	case Store:
	case Deflate:
		var err error
		if packed, err = flate.Compress(nil, data, deflation); err != nil {
			return err
		}
	default:
		return diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: h.Name}, "unsupported zip compression method")
	}
	h.CRC32 = crc32.ChecksumIEEE(data)
	h.Size, h.CompressedSize = uint64(len(data)), uint64(len(packed))
	h.Flags &^= flagDescriptor
	return w.raw(h, bytes.NewReader(packed))
}

// raw writes an entry from its stored bytes.
func (w *Writer) raw(h Header, stored io.Reader) error {
	h.Extra = dropZip64Extra(slices.Clone(h.Extra))
	f := h.fill()
	dst, err := w.zw.CreateRaw(&f)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, stored); err != nil {
		return copyError(err, h.Name)
	}
	return dst.Close()
}

// copyError tells damage in the archive being copied from a failure to read or
// write, which is passed on as it is.
func copyError(err error, name string) error {
	if errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrLimit) {
		return wrap(err, name)
	}
	var io_ *ioError
	if errors.As(err, &io_) {
		return io_.err
	}
	return err
}

// Create starts an entry whose content is streamed, so its sizes follow it in a
// data descriptor and the version needed is 2.0. The content ends at Close,
// which must be called before the next entry is added. A streamed entry is
// dated 1980-01-01.
func (w *Writer) Create(h Header) (io.WriteCloser, error) {
	h.CRC32, h.CompressedSize, h.Size = 0, 0, 0
	if !utf8.ValidString(h.Name) || !utf8.ValidString(h.Comment) {
		// Only Add can write a name that is not UTF-8 as it is stored.
		return &buffered{w: w, h: h}, nil
	}
	f := h.fill()
	f.RawName, f.RawComment = nil, nil
	return w.zw.Create(&f)
}

type buffered struct {
	bytes.Buffer
	w *Writer
	h Header
}

func (b *buffered) Close() error { return b.w.Add(b.h, b.Bytes()) }

// Copy writes an entry of another archive with its compressed bytes unchanged.
// Name, times and attributes are kept; the sizes are in the local header, so no
// data descriptor follows.
func (w *Writer) Copy(e *Entry) error {
	// An OpenDocument mimetype entry must need version 2.0 or applications
	// refuse the file, so an older one is written again.
	if e.z != nil && (e.Name != "mimetype" || e.VersionNeeded >= version20) {
		if err := w.zw.Copy(e.z); err != nil {
			return copyError(err, e.Name)
		}
		return nil
	}
	stored, err := e.OpenRaw()
	if err != nil {
		return err
	}
	h := e.Header
	h.Flags &^= flagDescriptor
	if h.Name == "mimetype" {
		h.VersionNeeded = max(h.VersionNeeded, version20)
	}
	return w.raw(h, stored)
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

// Inflate expands a raw deflate stream (RFC 1951) held in memory, refusing
// more than max bytes.
func Inflate(data []byte, max int64) ([]byte, error) {
	z := flate.NewReader(bytes.NewReader(data), flate.WithLimits(flate.Limits{MaxTotalSize: flate.Unlimited, MaxExpansionRatio: flate.Unlimited}))
	out, err := io.ReadAll(io.LimitReader(z, max+1))
	if err != nil {
		return nil, diag.NewError(diag.ErrFormat, "zip.damaged", diag.Location{}, "the compressed data is damaged")
	}
	if int64(len(out)) > max {
		return nil, limit("MaxPartSize", max, "")
	}
	return out, nil
}

// Compress returns data as a raw deflate stream, as [Writer.Add] stores it.
func Compress(data []byte) ([]byte, error) { return flate.Compress(nil, data, deflation) }
