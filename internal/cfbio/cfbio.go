// Package cfbio reads and writes compound files ([MS-CFB]). It is the seam over
// the container implementation, so it offers no more than the module needs:
// streams and storages by path, writing a whole new file, and the module's
// limits and errors.
//
// Paths are storage and stream names joined by "/", which no name may contain
// ([MS-CFB] 2.6.1); the empty path is the root storage. Names may begin with
// control characters, such as "\x05SummaryInformation", and are matched without
// regard to case.
package cfbio

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"math"
	"strings"

	"recursiveai.org/go/onearchive/cfb"

	"recursiveai.org/go/onedocument/diag"
)

// Magic starts every compound file.
const Magic = "\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"

// Entry is a stream or storage.
type Entry struct {
	Name    string
	Storage bool
	// Size is the length of a stream in bytes, and 0 for a storage.
	Size      int64
	CLSID     [16]byte
	StateBits uint32
	// Created and Modified are FILETIME values, 0 when not recorded.
	Created, Modified uint64
}

func entry(e *cfb.Entry) Entry {
	return Entry{Name: e.Name, Storage: e.IsDir(), Size: e.Size, CLSID: e.CLSID, StateBits: e.StateBits,
		Created: e.CreatedFileTime, Modified: e.ModifiedFileTime}
}

// Reader reads one compound file. It may be used by several goroutines if its
// source may.
type Reader struct {
	r   *cfb.Reader
	lim diag.Limits
	cut bool // the search of a damaged file stopped at its limit
}

// Defects lists what had to be repaired or left out to read the file; it is
// empty for a sound one.
func (f *Reader) Defects() []diag.Defect {
	var out []diag.Defect
	for _, d := range f.r.Damage() {
		sev := diag.Repaired
		switch d.Kind {
		case cfb.Truncated, cfb.DamagedMiniStream, cfb.DamagedEntry, cfb.BadLink, cfb.DamagedStream:
			sev = diag.Dropped
		}
		msg := "damaged " + d.Kind.String()
		if d.Err != nil {
			msg += ": " + d.Err.Error()
		}
		out = append(out, diag.Defect{Code: damagedCode, Severity: sev, Message: msg,
			Location: diag.At("", d.Offset)})
	}
	if f.cut {
		out = append(out, diag.Defect{Code: damagedCode, Severity: diag.Dropped,
			Message: "the search of the damaged file stopped at its limit"})
	}
	// [MS-CFB] 2.6.4: every entry is in the tree of its storage. One that no
	// link reaches is in no storage, so it is not listed with the others.
	for _, e := range f.r.Unreachable() {
		if len(out) >= f.lim.MaxDefects {
			break
		}
		out = append(out, diag.Defect{Code: damagedCode, Severity: diag.Dropped,
			Message: "a directory entry that no link reaches was ignored", Location: diag.Location{Part: e.Name}})
	}
	return out
}

const damagedCode = "packaging.compound-damaged"

// NewReader reads the allocation tables and the directory of the compound file
// of the given size in r. At most lim.MaxParts streams and storages are
// accepted. A damaged file is read as far as it can be, with what was wrong
// listed by Defects; one that cannot be is an error matching
// [diag.ErrFormat].
func NewReader(r io.ReaderAt, size int64, lim diag.Limits) (*Reader, error) {
	lim = lim.WithDefaults()
	f, err := cfb.NewReader(r, size, cfb.WithRecovery(),
		// Streams share no sectors, so the file's own size bounds them; a zero
		// field would mean the cfb package's own default.
		cfb.WithLimits(cfb.Limits{
			MaxEntries: int64(lim.MaxParts), MaxTotalSize: cfb.Unlimited,
			MaxNameLength: cfb.Unlimited, MaxNameDepth: cfb.Unlimited,
		}),
		// The last directory sector may have up to 31 unused places.
		cfb.WithMaxDirectoryEntries(int(min(int64(lim.MaxParts), math.MaxInt32-32))+32))
	// At the limit of the search the reader holds what was found before it.
	if err != nil && (f == nil || !errors.Is(err, cfb.ErrLimit)) {
		return nil, readError(err, lim)
	}
	return &Reader{f, lim, err != nil}, nil
}

// readError gives an error of the container the module's type; a failure of
// the caller's io.ReaderAt is passed through.
func readError(err error, lim diag.Limits) error {
	var le *cfb.LimitError
	switch {
	case errors.As(err, &le):
		// Entries are the only thing limited here.
		return &diag.LimitError{Limit: "MaxParts", Max: int64(lim.MaxParts)}
	case errors.Is(err, cfb.ErrFormat):
		e := diag.NewError(diag.ErrFormat, "packaging.damaged", diag.Location{}, "the compound file is damaged")
		e.Err = err
		return e
	}
	return err
}

func (f *Reader) find(path string) (*cfb.Entry, bool) {
	e := f.r.Root()
	if path == "" {
		return e, true
	}
	for name := range strings.SplitSeq(path, "/") {
		var ok bool
		if e, ok = e.Child(name); !ok {
			return nil, false
		}
	}
	return e, true
}

// Stat returns the stream or storage at path.
func (f *Reader) Stat(path string) (Entry, bool) {
	e, ok := f.find(path)
	if !ok {
		return Entry{}, false
	}
	return entry(e), true
}

// List returns what the storage at path holds, in the order of the directory
// tree. It returns nil if there is no storage at path.
func (f *Reader) List(path string) []Entry {
	e, ok := f.find(path)
	if !ok || !e.IsDir() {
		return nil
	}
	out := []Entry{}
	for c := range e.Children() {
		out = append(out, entry(c))
	}
	return out
}

func (f *Reader) stream(path string) (*cfb.Entry, error) {
	e, ok := f.find(path)
	if !ok || e.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return e, nil
}

// Open returns the stream at path. Nothing is read until the stream is. A path
// that names no stream is an error matching [fs.ErrNotExist].
func (f *Reader) Open(path string) (*io.SectionReader, error) {
	e, err := f.stream(path)
	if err != nil {
		return nil, err
	}
	return e.Open()
}

// ReadFile returns the whole of the stream at path, which may be no longer than
// the MaxPartSize limit.
func (f *Reader) ReadFile(path string) ([]byte, error) {
	e, err := f.stream(path)
	if err != nil {
		return nil, err
	}
	if e.Size > f.lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: f.lim.MaxPartSize, Location: diag.Location{Part: path}}
	}
	b, err := e.Append([]byte{})
	if err != nil {
		return nil, readError(err, f.lim)
	}
	return b, nil
}

// Node is an entry of a whole tree.
type Node struct {
	Entry
	// Parent is the index of the storage that holds the node; the root, the
	// first node, has -1.
	Parent int
	// Depth is the number of storages above the node; the root has 0.
	Depth int
	// Content reads a stream; nil for a storage.
	Content *io.SectionReader
}

// Tree returns the root and every entry below it, each after the storage that
// holds it and siblings in the order of the directory tree.
func (f *Reader) Tree() ([]Node, error) {
	root := f.r.Root()
	out := []Node{{Entry: entry(root), Parent: -1}}
	dirs := []*cfb.Entry{root}
	for i := 0; i < len(out); i++ {
		if !out[i].Storage {
			continue
		}
		for c := range dirs[i].Children() {
			n := Node{Entry: entry(c), Parent: i, Depth: out[i].Depth + 1}
			if !n.Storage {
				s, err := c.Open()
				if err != nil {
					return nil, readError(err, f.lim)
				}
				n.Content = s
			}
			out, dirs = append(out, n), append(dirs, c)
		}
	}
	return out, nil
}

// Version returns 3 for sectors of 512 bytes and 4 for sectors of 4096.
func (f *Reader) Version() int { return int(f.r.Header().MajorVersion) }

// RootEntries returns the streams and storages directly in the root storage.
func RootEntries(r io.ReaderAt, size int64, lim diag.Limits) ([]Entry, error) {
	f, err := NewReader(r, size, lim)
	if err != nil {
		return nil, err
	}
	return f.List(""), nil
}

// Item is a stream or storage of a file to be written.
type Item struct {
	// Path is the name of the item and of the storages that hold it, which
	// need no items of their own.
	Path string
	// Storage marks a storage; it then has no content.
	Storage bool
	// CLSID, StateBits, Created and Modified are recorded for a storage only;
	// the root, the storage with the empty path, records no creation time.
	CLSID             [16]byte
	StateBits         uint32
	Created, Modified uint64
	// Size is the length of the stream, which Content holds or Write produces.
	// Content is read while the file is written.
	Size    int64
	Content io.ReaderAt
	// Write, when set, writes exactly Size bytes while the file is written. The
	// functions run in the order of their items, so one can use what an earlier
	// one computed. A stream under 4096 bytes is held in memory.
	Write func(io.Writer) error
}

// Bytes is the item of a stream held in memory.
func Bytes(path string, data []byte) Item {
	return Item{Path: path, Size: int64(len(data)), Content: bytes.NewReader(data)}
}

// Write writes a new compound file holding the items. The same items give the
// same bytes: no times are recorded. Sectors are 512 bytes (version 3).
//
// Contents are read without being held in memory, in an order of the file's
// layout, not of the items.
func Write(w io.Writer, items []Item) error { return WriteVersion(w, 3, items) }

// WriteVersion is [Write] with sectors of 512 bytes (version 3) or 4096 bytes
// (version 4).
func WriteVersion(w io.Writer, version int, items []Item) error {
	if version != 4 {
		version = 3
	}
	f := newWriter(w, cfb.WithVersion(version))
	// An error of an item's own Write is returned as it is.
	var failed error
	for i := range items {
		it := items[i]
		if write := it.Write; write != nil {
			it.Write = func(w io.Writer) error {
				failed = write(w)
				return failed
			}
		}
		if err := add(f, &it); err != nil {
			return writeError(err)
		}
	}
	err := f.Close()
	if failed != nil {
		return failed
	}
	return writeError(err)
}

// newWriter returns a writer bounded only by what the format can hold.
func newWriter(w io.Writer, opts ...cfb.WriterOption) *cfb.Writer {
	return cfb.NewWriter(w, append(opts, cfb.WithWriterMaxDirectoryEntries(-1))...)
}

func add(f *cfb.Writer, it *Item) error {
	names := strings.Split(it.Path, "/")
	if it.Storage {
		m := cfb.Metadata{CLSID: it.CLSID, StateBits: it.StateBits, CreatedFileTime: it.Created, ModifiedFileTime: it.Modified}
		if it.Path == "" {
			m.CreatedFileTime = 0
			return f.Root().SetMetadata(m)
		}
		s, err := f.Root().At(names...)
		if err != nil {
			return err
		}
		return s.SetMetadata(m)
	}
	if it.Size > 0 && it.Content == nil && it.Write == nil {
		return &fs.PathError{Op: "create", Path: it.Path, Err: fs.ErrInvalid}
	}
	s, err := f.Root().At(names[:len(names)-1]...)
	if err != nil {
		return err
	}
	if it.Write != nil {
		return s.AddFunc(names[len(names)-1], it.Size, it.Write)
	}
	return s.AddReaderAt(names[len(names)-1], it.Content, it.Size)
}

func writeError(err error) error {
	var pe *fs.PathError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &pe) && pe.Op == "read":
		return pe.Err // of the item's content
	case errors.Is(err, fs.ErrInvalid) || errors.Is(err, fs.ErrExist):
		e := diag.NewError(diag.ErrInvalid, "packaging.invalid-compound-file", diag.Location{},
			"a compound file name is invalid or used twice, or content is missing")
		e.Err = err
		return e
	case errors.Is(err, cfb.ErrUnsupported):
		e := diag.NewError(diag.ErrUnsupported, "packaging.compound-file-too-large", diag.Location{},
			"a compound file of 2 GB or more cannot be written")
		e.Err = err
		return e
	}
	return err
}

// Rewrite writes the file again with the content of the streams in replace,
// by path, in place of their own. Storages, streams and their metadata are
// otherwise kept.
func (f *Reader) Rewrite(w io.Writer, replace map[string][]byte) error {
	out := newWriter(w)
	if err := rewrite(out.Root(), f.r.Root(), "", replace); err != nil {
		return writeError(err)
	}
	return writeError(out.Close())
}

// rewrite recurses only along the replaced paths, which are the caller's.
func rewrite(to *cfb.StorageWriter, from *cfb.Entry, prefix string, replace map[string][]byte) error {
	if err := to.SetMetadata(from.Metadata()); err != nil {
		return err
	}
	for c := range from.Children() {
		path := prefix + c.Name
		var err error
		switch {
		case !c.IsDir():
			if data, ok := replace[path]; ok {
				err = to.Add(c.Name, data)
			} else {
				var s *io.SectionReader
				if s, err = c.Open(); err == nil {
					err = to.AddReaderAt(c.Name, s, c.Size)
				}
			}
		default:
			var s *cfb.StorageWriter
			if s, err = to.CreateStorage(c.Name, c.Metadata()); err != nil {
				break
			}
			if under(replace, path+"/") {
				err = rewrite(s, c, path+"/", replace)
			} else {
				err = s.CopyFrom(c)
			}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func under(paths map[string][]byte, prefix string) bool {
	for p := range paths {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}
