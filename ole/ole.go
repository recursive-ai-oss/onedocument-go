// Package ole reads, edits and writes compound files ([MS-CFB]), the containers
// of the binary Office formats and of encrypted and embedded files: a tree of
// storages, which are like folders, and streams, which are like files.
//
// Listing what a compound file holds. Close a File that OpenFile opened.
//
//	file, err := ole.OpenFile("old.doc")
//	if err != nil {
//		return err
//	}
//	defer file.Close()
//	for entry := range file.Entries() {
//		fmt.Println(entry.Path)
//	}
//
// Paths are names joined by "/", with or without one in front; "" and "/" are
// the root storage. Names compare without regard to case and may begin with
// control characters, as "\x05SummaryInformation" does.
//
// A damaged file is read as far as it can be, with what was wrong returned by
// [File.Defects]. A file that is not changed is written back byte for byte; a
// changed one is laid out anew, keeping every name, content, class, state bit
// and time.
//
// The package also handles OLE objects ([MS-OLEDS]), which are storages of
// streams. [File.ObjectStorage] and [File.ObjectStorages] give the objects of
// a binary Office file, and [ObjectStorage.Compound] copies one out. For an
// OOXML document, [Objects] lists the objects its parts refer to,
// [Object.File] gets the embedded file out, [Object.Replace] and
// [Object.Remove] change them, and [NewEmbedding] makes new ones, which the
// document, spreadsheet and presentation packages add. The property sets that
// compound files keep are in the package propset.
//
// Nothing is run, activated or fetched: an object is only bytes, and the target
// of a link is only text. Names and paths that come from a file are whatever
// its author wrote; check them before using one as a file name.
package ole

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"io/fs"
	"iter"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/internal/cfbio"
)

// CLSID is the object class of a storage, as its 16 stored bytes.
type CLSID [16]byte

// The first three groups of a GUID are stored little-endian ([MS-DTYP] 2.3.4).
var clsidOrder = [16]int{3, 2, 1, 0, 5, 4, 7, 6, 8, 9, 10, 11, 12, 13, 14, 15}

// String returns the class in the usual form, such as
// "00020906-0000-0000-c000-000000000046".
func (c CLSID) String() string {
	var b []byte
	for i, at := range clsidOrder {
		if i == 4 || i == 6 || i == 8 || i == 10 {
			b = append(b, '-')
		}
		b = hex.AppendEncode(b, c[at:at+1])
	}
	return string(b)
}

// ParseCLSID reads the form [CLSID.String] writes, in either case and with or
// without braces.
func ParseCLSID(s string) (CLSID, error) {
	t := strings.TrimSuffix(strings.TrimPrefix(s, "{"), "}")
	var c CLSID
	if len(t) == 36 && t[8] == '-' && t[13] == '-' && t[18] == '-' && t[23] == '-' {
		if b, err := hex.DecodeString(strings.ReplaceAll(t, "-", "")); err == nil && len(b) == 16 {
			for i, at := range clsidOrder {
				c[at] = b[i]
			}
			return c, nil
		}
	}
	return c, invalid("", "not a class identifier: "+s)
}

// Metadata is what a storage records about itself besides its name. Zero
// fields are not recorded. Times are kept to 100 ns; the root records no
// creation time.
type Metadata struct {
	Class             CLSID
	StateBits         uint32
	Created, Modified time.Time
}

// Entry describes a stream or a storage.
type Entry struct {
	// Path is the names from the root, each after a "/"; the root's is "/".
	Path, Name string
	Storage    bool
	// Size is the length of a stream in bytes; 0 for a storage.
	Size int64
	// Metadata is recorded by storages only.
	Metadata
}

type node struct {
	name              string
	storage           bool
	class             CLSID
	state             uint32
	created, modified uint64 // FILETIME
	content           io.ReaderAt
	size              int64
	kids              []*node
	index             map[string]*node // of kids, by folded name
}

// File is a compound file. It may be read by several goroutines at once, but
// not while one of them changes it.
type File struct {
	lim     diag.Limits
	root    *node
	count   int // entries below the root
	src     io.ReaderAt
	size    int64
	file    *atomicfile.Source
	version int
	changed bool
	defects []diag.Defect
}

type config struct{ lim diag.Limits }

// Option configures [New] and the functions that open a file.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
// MaxParts bounds the streams and storages, and MaxStorageDepth their nesting.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

func newFile(opts []Option) *File {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	return &File{lim: c.lim.WithDefaults(), root: &node{name: "Root Entry", storage: true}, version: 3}
}

// New returns an empty compound file, written with 512-byte sectors.
func New(opts ...Option) *File {
	f := newFile(opts)
	f.changed = true
	return f
}

// Open reads the directory of the compound file of the given size in r, which
// must stay usable and unchanged while the File is. Streams are read when
// asked for. Input that cannot be read as a compound file is an error matching
// [diag.ErrFormat].
func Open(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	f := newFile(opts)
	if err := f.load(r, size); err != nil {
		return nil, err
	}
	return f, nil
}

// OpenBytes is [Open] of a file held in memory, which must not be changed while
// the File is in use.
func OpenBytes(b []byte, opts ...Option) (*File, error) {
	return Open(bytes.NewReader(b), int64(len(b)), opts...)
}

// OpenFile opens the file at path. [File.Close] releases it.
func OpenFile(path string, opts ...Option) (*File, error) {
	src, err := atomicfile.Open(path)
	if err != nil {
		return nil, err
	}
	f, err := Open(src, src.Size(), opts...)
	if err != nil {
		src.Close()
		return nil, err
	}
	f.file = src
	return f, nil
}

// Close releases the file opened by [OpenFile], after which its streams cannot
// be read. It does nothing for other files.
func (f *File) Close() error { return f.file.Close() }

func (f *File) load(r io.ReaderAt, size int64) error {
	c, err := cfbio.NewReader(r, size, f.lim)
	if err != nil {
		return err
	}
	tree, err := c.Tree()
	if err != nil {
		return err
	}
	f.src, f.size, f.version, f.defects = r, size, c.Version(), c.Defects()
	nodes := make([]*node, len(tree))
	for i, t := range tree {
		n := &node{name: t.Name, storage: t.Storage, class: t.CLSID, state: t.StateBits,
			created: t.Created, modified: t.Modified, size: t.Size}
		if t.Content != nil {
			n.content = t.Content
		}
		if t.Parent < 0 {
			f.root, nodes[i] = n, n
			continue
		}
		parent := nodes[t.Parent]
		if parent == nil {
			continue // inside a storage that was left out
		}
		if t.Depth > f.lim.MaxStorageDepth {
			return &diag.LimitError{Limit: "MaxStorageDepth", Max: int64(f.lim.MaxStorageDepth)}
		}
		if n.name == "" || strings.Contains(n.name, "/") {
			f.defects = append(f.defects, diag.Defect{Code: "packaging.invalid-name", Severity: diag.Dropped,
				Message: "an entry whose name no path can give was left out", Location: diag.Location{Part: n.name}})
			continue
		}
		if parent.index[fold(n.name)] != nil {
			f.defects = append(f.defects, diag.Defect{Code: "packaging.duplicate-name", Severity: diag.Dropped,
				Message: "a name appears twice in a storage; the first is used", Location: diag.Location{Part: n.name}})
			continue
		}
		parent.add(n)
		nodes[i] = n
		f.count++
	}
	return nil
}

// Defects returns what had to be repaired or left out to read the file.
func (f *File) Defects() []diag.Defect { return slices.Clone(f.defects) }

// Modified reports whether the file has been changed since it was opened.
func (f *File) Modified() bool { return f.changed }

func fold(name string) string { return strings.ToUpper(name) }

func (n *node) add(c *node) {
	if n.index == nil {
		n.index = map[string]*node{}
	}
	n.index[fold(c.name)] = c
	n.kids = append(n.kids, c)
}

func names(path string) []string {
	if path = strings.Trim(path, "/"); path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

// find returns the node at path and the path as stored, or nil.
func (f *File) find(path string) (*node, string) {
	n, stored := f.root, ""
	for _, name := range names(path) {
		if n = n.index[fold(name)]; n == nil {
			return nil, ""
		}
		stored += "/" + n.name
	}
	if stored == "" {
		stored = "/"
	}
	return n, stored
}

func fileTime(v uint64) time.Time {
	if v == 0 || v >= 1<<63 {
		return time.Time{}
	}
	t := time.Unix(int64(v/1e7)-epochSeconds, int64(v%1e7)*100).UTC()
	if t.Year() > 9999 {
		return time.Time{}
	}
	return t
}

// epochSeconds is the time from 1601 to 1970.
const epochSeconds = 11_644_473_600

func storedTime(t time.Time) (uint64, bool) {
	if t.IsZero() {
		return 0, true
	}
	s := t.Unix() + epochSeconds
	if s < 0 || t.Year() > 9999 {
		return 0, false
	}
	return uint64(s)*1e7 + uint64(t.Nanosecond()/100), true
}

func (n *node) entry(path string) Entry {
	e := Entry{Path: path, Name: n.name, Storage: n.storage, Size: n.size}
	if n.storage {
		e.Metadata = Metadata{n.class, n.state, fileTime(n.created), fileTime(n.modified)}
		e.Size = 0
	}
	return e
}

// Root returns the root storage.
func (f *File) Root() Entry { return f.root.entry("/") }

// Stat returns the stream or storage at path.
func (f *File) Stat(path string) (Entry, bool) {
	n, stored := f.find(path)
	if n == nil {
		return Entry{}, false
	}
	return n.entry(stored), true
}

// Entries iterates over everything below the root, depth first, each storage
// before what it holds. The file must not be changed during the iteration.
func (f *File) Entries() iter.Seq[Entry] {
	return func(yield func(Entry) bool) {
		f.walk(func(n *node, path string) bool { return n == f.root || yield(n.entry(path)) })
	}
}

// walk visits the root, whose path is "", and everything below it, depth
// first, until visit returns false.
func (f *File) walk(visit func(n *node, path string) bool) {
	type item struct {
		n    *node
		path string
	}
	for stack := []item{{f.root, ""}}; len(stack) > 0; {
		it := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !visit(it.n, it.path) {
			return
		}
		for _, c := range slices.Backward(it.n.kids) {
			stack = append(stack, item{c, it.path + "/" + c.name})
		}
	}
}

func (f *File) stream(path string) (*node, error) {
	n, _ := f.find(path)
	if n == nil || n.storage {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return n, nil
}

// Stream returns a reader of the stream at path. Nothing is read until it is
// used. A path that names no stream is an error matching [fs.ErrNotExist].
func (f *File) Stream(path string) (*io.SectionReader, error) {
	n, err := f.stream(path)
	if err != nil {
		return nil, err
	}
	return io.NewSectionReader(n.content, 0, n.size), nil
}

// ReadFile returns the whole of the stream at path, which may be no longer
// than the MaxPartSize limit.
func (f *File) ReadFile(path string) ([]byte, error) {
	n, err := f.stream(path)
	if err != nil {
		return nil, err
	}
	if n.size > f.lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: f.lim.MaxPartSize, Location: diag.Location{Part: path}}
	}
	data := make([]byte, n.size)
	if got, err := n.content.ReadAt(data, 0); got < len(data) {
		return nil, err
	}
	return data, nil
}

func invalid(path, msg string) error {
	return diag.NewError(diag.ErrInvalid, "packaging.invalid-compound-file", diag.Location{Part: path}, msg)
}

// validName reports whether a new entry may have this name: 1 to 31 UTF-16
// code units without "/", "\", ":", "!" or a null ([MS-CFB] 2.6.1).
func validName(name string) bool {
	return name != "" && utf8.ValidString(name) && !strings.ContainsAny(name, "/\\:!\x00") &&
		len(utf16.Encode([]rune(name))) <= 31
}

// create returns the node at path, making it and the storages above it if need
// be. Nothing is changed when it fails.
func (f *File) create(path string, storage bool) (n *node, existed bool, err error) {
	parts := names(path)
	if len(parts) > f.lim.MaxStorageDepth {
		return nil, false, &diag.LimitError{Limit: "MaxStorageDepth", Max: int64(f.lim.MaxStorageDepth)}
	}
	n = f.root
	i := 0
	for ; i < len(parts); i++ {
		c := n.index[fold(parts[i])]
		if c == nil {
			break
		}
		if n = c; !n.storage && i < len(parts)-1 {
			return nil, false, invalid(path, "a stream holds nothing")
		}
	}
	if i == len(parts) {
		if n.storage != storage {
			return nil, false, invalid(path, "the name is taken by the other kind of entry")
		}
		return n, true, nil
	}
	for _, name := range parts[i:] {
		if !validName(name) {
			return nil, false, invalid(path, "a name is empty, too long or holds a character it may not")
		}
	}
	if f.count+len(parts)-i > f.lim.MaxParts {
		return nil, false, &diag.LimitError{Limit: "MaxParts", Max: int64(f.lim.MaxParts), Location: diag.Location{Part: path}}
	}
	for ; i < len(parts); i++ {
		c := &node{name: parts[i], storage: storage || i < len(parts)-1}
		n.add(c)
		n = c
		f.count++
	}
	return n, false, nil
}

func (f *File) put(n *node, data []byte) {
	n.content, n.size = bytes.NewReader(data), int64(len(data))
	f.changed = true
}

// AddStream adds a stream, and the storages above it that are not there. It
// fails with [diag.ErrInvalid] when the name is taken or cannot be stored.
// data is retained.
func (f *File) AddStream(path string, data []byte) error {
	if n, _ := f.find(path); n != nil {
		return invalid(path, "the name is taken")
	}
	return f.SetStream(path, data)
}

// SetStream is [File.AddStream] that replaces the content of a stream that is
// there.
func (f *File) SetStream(path string, data []byte) error {
	n, _, err := f.create(path, false)
	if err != nil {
		return err
	}
	f.put(n, data)
	return nil
}

// SetStorage records the metadata of the storage at path, adding it and the
// storages above it if they are not there. Path "/" is the root.
func (f *File) SetStorage(path string, m Metadata) error {
	created, ok1 := storedTime(m.Created)
	modified, ok2 := storedTime(m.Modified)
	if !ok1 || !ok2 {
		return invalid(path, "a time before 1601 or after 9999 cannot be stored")
	}
	n, _, err := f.create(path, true)
	if err != nil {
		return err
	}
	if n == f.root {
		created = 0
	}
	n.class, n.state, n.created, n.modified = m.Class, m.StateBits, created, modified
	f.changed = true
	return nil
}

// Remove removes the stream or storage at path, with everything it holds, and
// reports whether there was one. The root cannot be removed.
func (f *File) Remove(path string) bool {
	parts := names(path)
	if len(parts) == 0 {
		return false
	}
	parent, _ := f.find(strings.Join(parts[:len(parts)-1], "/"))
	if parent == nil {
		return false
	}
	key := fold(parts[len(parts)-1])
	n := parent.index[key]
	if n == nil {
		return false
	}
	delete(parent.index, key)
	parent.kids = slices.DeleteFunc(parent.kids, func(c *node) bool { return c == n })
	for stack := []*node{n}; len(stack) > 0; {
		c := stack[len(stack)-1]
		stack = append(stack[:len(stack)-1], c.kids...)
		f.count--
	}
	f.changed = true
	return true
}

// WriteTo writes the file. One that has not been changed is copied as it is.
// The same content always gives the same bytes.
func (f *File) WriteTo(w io.Writer) (int64, error) {
	return f.writeTo(w)
}

// WriteToContext is [File.WriteTo], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func (f *File) WriteToContext(ctx context.Context, w io.Writer) (int64, error) {
	n, err := f.writeTo(atomicfile.Writer(ctx, w))
	if e := ctx.Err(); e != nil {
		err = e
	}
	return n, err
}

func (f *File) writeTo(w io.Writer) (int64, error) {
	c := &counter{w: w}
	if !f.changed {
		_, err := io.Copy(c, io.NewSectionReader(f.src, 0, f.size))
		return c.n, err
	}
	var items []cfbio.Item
	f.walk(func(n *node, path string) bool {
		item := cfbio.Item{Path: strings.TrimPrefix(path, "/"), Storage: n.storage}
		if n.storage {
			item.CLSID, item.StateBits, item.Created, item.Modified = n.class, n.state, n.created, n.modified
		} else {
			item.Size, item.Content = n.size, n.content
		}
		items = append(items, item)
		return true
	})
	err := cfbio.WriteVersion(c, f.version, items)
	return c.n, err
}

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// SaveFile writes the file to path through a temporary file that is renamed
// over it, so a failure leaves an existing file as it was. path may be the file
// that was opened.
func (f *File) SaveFile(path string) error { return f.SaveFileContext(context.Background(), path) }

// SaveFileContext is [File.SaveFile], abandoned when ctx is done.
func (f *File) SaveFileContext(ctx context.Context, path string) error {
	return atomicfile.Write(ctx, path, f.file, func(w io.Writer) error {
		_, err := f.WriteTo(w)
		return err
	})
}
