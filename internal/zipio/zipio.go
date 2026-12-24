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
	"hash/crc32"
	"io"
	"slices"
	"unicode/utf8"

	"recursiveai.org/go/onearchive/flate"
	"recursiveai.org/go/onearchive/zip"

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
	deflation = 6        // the compression level of what is written

	ratioFloor = 32 << 20 // the expansion ratio is not judged below this size

	// maxWindow bounds what a decoder may set aside for its window or model
	// because a file asks for it. Only Deflate is read here, which needs 32 KiB,
	// but the search of a damaged archive decodes entries of other methods too.
	maxWindow = 8 << 20

	localSig   = "PK\x03\x04" // starts a local file header (APPNOTE 4.3.7)
	maxVersion = 63           // the highest version needed APPNOTE 4.4.3.2 has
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
	z       *zip.Entry
	scanned bool // found from its local header, the directory being unusable
	lim     diag.Limits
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
// used the local file headers are scanned instead, and entries of which not all
// the data is there are left out. Damage returns what was found wrong.
func NewReader(r io.ReaderAt, size int64, lim diag.Limits) (*Reader, error) {
	lim = lim.WithDefaults()
	src := source{r}
	opts := []zip.ReaderOption{
		// Every limit is set here: a zero field would mean the zip package's
		// own default.
		zip.WithLimits(zip.Limits{
			MaxEntries: int64(lim.MaxParts), MaxTotalSize: lim.MaxTotalSize,
			MaxExpansionRatio: lim.MaxExpansionRatio,
			MaxNameLength:     zip.Unlimited, MaxNameDepth: zip.Unlimited,
			MaxWindowSize: maxWindow, MaxMemory: maxWindow,
		}),
		// Room for long names and extra fields in every record.
		zip.WithMaxDirectorySize(max(128<<20, int64(min(lim.MaxParts, 1<<40))*512)),
	}
	// Damage is made up for only in a file that starts as an archive does:
	// anything else may hold an archive that is not the file itself.
	var sig [len(localSig)]byte
	n, _ := src.ReadAt(sig[:], 0)
	recovery := n == len(sig) && string(sig[:]) == localSig
	if recovery {
		opts = append(opts, zip.WithRecovery(),
			// Headers inside damaged data must not make the same bytes be
			// examined over and over.
			zip.WithMaxRecoveryBytes(4*min(size, 1<<60)+1<<20))
	}
	zr, err := zip.NewReader(src, size, opts...)
	// At the limit of the search the reader holds what was found before it.
	if err != nil && (zr == nil || !errors.Is(err, zip.ErrLimit)) {
		return nil, wrap(err, "")
	}
	scanned := slices.ContainsFunc(zr.Damage(), func(d zip.Damage) bool { return d.Kind == zip.DirectoryUnusable })
	out := &Reader{comment: string(zr.RawComment())}
	for f, err := range zr.Entries() {
		if err != nil {
			return nil, wrap(err, "")
		}
		e := &Entry{
			Header: Header{
				Name: string(f.RawName), Comment: string(f.RawComment), Extra: f.Extra, Method: uint16(f.Method), Flags: f.Flags,
				CRC32: f.CRC32, CompressedSize: uint64(f.CompressedSize), Size: uint64(f.Size),
				VersionNeeded: f.ReaderVersion, CreatorVersion: f.CreatorVersion,
				DOSDate: f.DOSDate, DOSTime: f.DOSTime, ExternalAttrs: f.ExternalAttrs,
			},
			z:       f,
			scanned: scanned,
			lim:     lim,
		}
		if scanned && e.VersionNeeded > maxVersion {
			e.VersionNeeded = version20
		}
		out.entries = append(out.entries, e)
	}
	// The limits apply to what is listed, so entries found by scanning are
	// checked only once those that cannot be read are gone.
	if !scanned {
		if err := out.check(size, lim); err != nil {
			return nil, err
		}
	}
	if !recovery {
		return out, nil
	}
	// Looking at each local header now finds what is wrong with it while the
	// damage can still be reported with the rest.
	var lost []*Entry
	broken := map[int64]bool{}
	for _, e := range out.entries {
		if _, err := e.z.OpenRaw(); errors.Is(err, zip.ErrFormat) || scanned && errors.Is(err, zip.ErrLimit) {
			broken[e.z.Offset] = true
			if scanned {
				lost = append(lost, e)
			}
		}
	}
	for _, d := range zr.Damage() {
		out.note(lim, damage(d, broken[d.Offset]))
	}
	if len(lost) > 0 {
		out.entries = slices.DeleteFunc(out.entries, func(e *Entry) bool { return broken[e.z.Offset] })
		for _, e := range lost {
			out.note(lim, diag.Defect{Code: damagedCode, Severity: diag.Dropped, Message: "an entry could not be recovered",
				Location: diag.At(e.Name, e.z.Offset)})
		}
	}
	if scanned {
		if len(out.entries) == 0 {
			return nil, wrap(errors.New("no entries could be recovered"), "")
		}
		if err := out.check(size, lim); err != nil {
			return nil, err
		}
	}
	return out, nil
}

const damagedCode = "packaging.zip-damaged"

func (r *Reader) note(lim diag.Limits, d diag.Defect) {
	if len(r.damage) < lim.MaxDefects {
		r.damage = append(r.damage, d)
	}
}

// damage describes what the zip reader found. unreadable says that the entry
// concerned cannot be read all the same.
func damage(d zip.Damage, unreadable bool) diag.Defect {
	sev, msg := diag.Repaired, "the zip container is damaged"
	switch d.Kind {
	case zip.DirectoryUnusable:
		msg = "the zip directory is unusable; entries were found by scanning"
	case zip.SkippedBytes:
		msg = "bytes that belong to no entry were passed over"
	case zip.DamagedEntry:
		msg = "an entry is damaged"
	case zip.Truncated:
		sev, msg = diag.Dropped, "the zip file ends early"
	case zip.SearchCut:
		sev, msg = diag.Dropped, "the search for entries stopped at its limit"
	}
	if unreadable {
		sev = diag.Dropped
	}
	return diag.Defect{Code: damagedCode, Severity: sev, Message: msg, Location: diag.At(d.Name, d.Offset)}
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
	r, err := e.z.Open()
	if err != nil {
		return nil, wrap(err, e.Name)
	}
	return &reading{r, e.Name}, nil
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

// ReadAll returns the whole content of the entry, which must not exceed the
// MaxPartSize limit.
func (e *Entry) ReadAll() ([]byte, error) {
	if e.Size > uint64(e.lim.MaxPartSize) {
		return nil, limit("MaxPartSize", e.lim.MaxPartSize, e.Name)
	}
	if err := e.supported(); err != nil {
		return nil, err
	}
	data, err := e.z.Append(nil)
	if err != nil {
		return nil, wrap(err, e.Name)
	}
	if data == nil {
		data = []byte{}
	}
	return data, nil
}

// Writer writes an archive to a stream. Its output depends only on the calls
// made.
type Writer struct {
	zw    *zip.Writer
	level int // of Deflate
}

// NewWriter returns a Writer to w. The entries are written without seeking.
func NewWriter(w io.Writer) *Writer {
	return &Writer{zip.NewWriter(struct{ io.Writer }{w}, zip.WithDataDescriptors(zip.DescriptorAlways)), deflation}
}

// NewWriterLevel is [NewWriter] with a Deflate level from 0 to 9.
func NewWriterLevel(w io.Writer, level int) *Writer {
	return &Writer{zip.NewWriter(struct{ io.Writer }{w}, zip.WithDataDescriptors(zip.DescriptorAlways),
		zip.WithLevel(level)), level}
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
	p, err := w.Pack(h, data)
	if err != nil {
		return err
	}
	return w.AddPacked(h, p)
}

// Packed is the content of an entry as it is stored.
type Packed struct {
	data []byte
	crc  uint32
	size int
}

// Pack compresses the content of an entry ahead of its turn. It may be called
// for several entries at once.
func (w *Writer) Pack(h Header, data []byte) (Packed, error) {
	packed := data
	switch h.Method {
	case Store:
	case Deflate:
		var err error
		if packed, err = flate.Compress(nil, data, w.level); err != nil {
			return Packed{}, err
		}
	default:
		return Packed{}, diag.NewError(diag.ErrUnsupported, "unsupported.feature", diag.Location{Part: h.Name}, "unsupported zip compression method")
	}
	return Packed{packed, crc32.ChecksumIEEE(data), len(data)}, nil
}

// AddPacked is [Writer.Add] of content that [Writer.Pack] made with the same
// method.
func (w *Writer) AddPacked(h Header, p Packed) error {
	h.CRC32 = p.crc
	h.Size, h.CompressedSize = uint64(p.size), uint64(len(p.data))
	h.Flags &^= flagDescriptor
	return w.raw(h, bytes.NewReader(p.data))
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
	if !e.scanned && (e.Name != "mimetype" || e.VersionNeeded >= version20) {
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
