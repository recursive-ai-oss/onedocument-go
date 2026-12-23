// Package docbin reads Word binary files ([MS-DOC]), the .doc and .dot files of
// Word 97 to 2007, and the text of Word 6.0 and Word 95 files. Writing them is
// not supported.
//
// Converting a .doc file. The report says what was not carried over.
//
//	doc, report, err := docbin.ReadFile("old.doc")
//	if err != nil {
//		return err
//	}
//	fmt.Println(report.Losses())
//	if err := doc.SaveFile("new.docx"); err != nil {
//		return err
//	}
//
// It has two layers. [Read] converts a file to a [document.Document] and says
// what the conversion could not carry. [Open] gives a [File], which shows the
// file's own structures: the file information block, the piece table, the
// text of each part, the property modifiers of paragraphs and runs, styles,
// fonts, lists and sections.
//
// Files are read into memory. Damage that the text does not depend on is
// reported as defects and the text is still read. Encrypted files open with
// [WithPassword]. Macros are never run; the VBA project is carried into the
// document, which is then a macro-enabled one.
package docbin

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
)

type config struct {
	lim      diag.Limits
	password string
	stop     *stop.Check // of a read under a context
}

// Option configures how a file is opened.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
// MaxPartSize bounds each stream of the compound file and each part of a
// converted document.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword gives the password of an encrypted file. Without one only the
// passwords Word uses by itself are tried.
func WithPassword(password string) Option {
	return option(func(c *config) { c.password = password })
}

// File is a Word binary file that has been read. It may be used by several
// goroutines at once.
type File struct {
	lim diag.Limits
	log *diag.Log
	cfb *cfbio.Reader

	word, table, data []byte

	info   FIB
	pieces []Piece
	prcs   [][]byte
	text   []uint16

	chars []charRun
	paras []paraRun

	styles    []Style
	defFonts  [4]int // the stylesheet's ascii, East Asian, other and complex script fonts
	fonts     []Font
	lists     []List
	overrides []ListOverride
	sections  []Section
	stories   []Story

	codePage  int // of the text of a Word 6 or 95 file
	encrypted bool
	password  string            // as the caller gave it, when the file is encrypted
	summaries map[string][]byte // decrypted property set streams
	stop      *stop.Check       // nil unless [ReadContext] is reading
}

// Open reads the file of the given size in r. The whole of it that is used is
// read before Open returns, except embedded objects and document properties,
// which are read when converting.
//
// A file that is not a Word binary file fails with an error matching
// [diag.ErrFormat], an encrypted one without its password with
// [diag.ErrPassword].
func Open(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	return open(r, size, newConfig(opts))
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	return c
}

func open(r io.ReaderAt, size int64, c config) (*File, error) {
	c.lim = c.lim.WithDefaults()
	compound, err := cfbio.NewReader(r, size, c.lim)
	if err != nil {
		return nil, err
	}
	f := &File{stop: c.stop, lim: c.lim, log: diag.NewLog(c.lim.MaxDefects), cfb: compound, codePage: 1252}
	for _, d := range compound.Defects() {
		f.log.Add(d)
	}
	f.word, err = f.stream("WordDocument")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, formatError("doc.no-word-stream", "", 0, "there is no WordDocument stream: this is not a Word binary file")
	}
	if err != nil {
		return nil, err
	}
	if err := f.readFIB(); err != nil {
		return nil, err
	}
	var plain *officecrypt.Binary
	if f.info.Encrypted {
		if f.info.Legacy() {
			return nil, diag.NewError(diag.ErrUnsupported, "doc.legacy-encrypted", diag.Location{}, "encrypted Word 6 and 95 files cannot be read")
		}
		plain, err = officecrypt.DecryptBinary(r, size, c.password, officecrypt.WithLimits(c.lim))
		if err != nil {
			return nil, err
		}
		f.encrypted, f.password = true, c.password
		f.summaries = plain.Streams
		if b, ok := plain.Streams["WordDocument"]; ok && len(b) >= 34 {
			// Most of the file information block is encrypted too.
			f.word = b
			if err := f.readFIB(); err != nil {
				return nil, err
			}
		}
	}
	if !f.info.Legacy() {
		name := "0Table"
		if f.info.Table1 {
			name = "1Table"
		}
		f.table, err = f.stream(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, formatError("doc.no-table-stream", name, 0, "the table stream "+name+" is missing")
		}
		if err != nil {
			return nil, err
		}
		if f.data, err = f.stream("Data"); err != nil && !errors.Is(err, fs.ErrNotExist) {
			f.defect("doc.data-stream", diag.Dropped, "Data", 0, "the Data stream cannot be read: "+err.Error())
		}
	}
	if plain != nil {
		if b, ok := plain.Streams[map[bool]string{false: "0Table", true: "1Table"}[f.info.Table1]]; ok {
			f.table = b
		}
		if b, ok := plain.Streams["Data"]; ok {
			f.data = b
		}
	}
	if f.info.Legacy() {
		err = f.readLegacy()
	} else {
		err = f.read()
	}
	if err != nil {
		return nil, err
	}
	return f, nil
}

// OpenBytes reads a file held in memory.
func OpenBytes(b []byte, opts ...Option) (*File, error) {
	return Open(bytes.NewReader(b), int64(len(b)), opts...)
}

// OpenFile reads the file at path. Nothing needs closing afterwards.
func OpenFile(path string, opts ...Option) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return OpenBytes(b, opts...)
}

func (f *File) read() error {
	if err := f.readPieces(); err != nil {
		return err
	}
	f.readStories()
	f.readFonts()
	f.readStyles()
	f.readLists()
	if err := f.readRuns(); err != nil {
		return err
	}
	f.readSections()
	return nil
}

func (f *File) stream(name string) ([]byte, error) { return f.cfb.ReadFile(name) }

// Info returns the file information block.
func (f *File) Info() FIB { return f.info }

// Encrypted reports whether the file was encrypted.
func (f *File) Encrypted() bool { return f.encrypted }

// Defects returns what was wrong with the file and was repaired or left out.
func (f *File) Defects() []diag.Defect { return f.log.Defects() }

func (f *File) defect(code string, sev diag.Severity, stream string, offset int, msg string) {
	f.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: diag.At(stream, int64(offset))})
}

func formatError(code, stream string, offset int, msg string) error {
	return diag.NewError(diag.ErrFormat, code, diag.At(stream, int64(offset)), msg)
}

// region returns the part of the table stream that a pair of the file
// information block names. What runs past the end is cut off and reported.
func (f *File) region(i int, name string) []byte { return f.regionTo(f.log, i, name) }

func (f *File) regionTo(log *diag.Log, i int, name string) []byte {
	p := f.info.Pair(i)
	if p.Length == 0 {
		return nil
	}
	src, stream := f.table, "table"
	if f.info.Legacy() {
		src, stream = f.word, "WordDocument"
	}
	if int64(p.Offset) >= int64(len(src)) {
		log.Add(diag.Defect{Code: "doc.outside-stream", Severity: diag.Dropped, Location: diag.At(stream, int64(p.Offset)), Message: name + " lies outside its stream"})
		return nil
	}
	b := src[p.Offset:]
	if int64(p.Length) > int64(len(b)) {
		log.Add(diag.Defect{Code: "doc.truncated", Severity: diag.Repaired, Location: diag.At(stream, int64(p.Offset)), Message: name + " runs past the end of its stream"})
		return b
	}
	return b[:p.Length]
}

// Lookup of a storage of the compound file, for embedded objects.
func (f *File) hasStorage(path string) bool {
	e, ok := f.cfb.Stat(path)
	return ok && e.Storage
}

// storageItems returns what the storage at path holds, with paths below it, for
// writing into a compound file of its own.
func (f *File) storageItems(path string, limit *int64) ([]cfbio.Item, error) {
	root, ok := f.cfb.Stat(path)
	if !ok || !root.Storage {
		return nil, fs.ErrNotExist
	}
	items := []cfbio.Item{{Storage: true, CLSID: root.CLSID}}
	queue := []string{""}
	for len(queue) > 0 {
		rel := queue[0]
		queue = queue[1:]
		at := path
		if rel != "" {
			at += "/" + rel
		}
		for _, e := range f.cfb.List(at) {
			name := strings.TrimPrefix(rel+"/"+e.Name, "/")
			if len(items) > 4096 || strings.Count(name, "/") > 16 {
				return nil, &diag.LimitError{Limit: "MaxParts", Max: 4096}
			}
			if e.Storage {
				items = append(items, cfbio.Item{Path: name, Storage: true, CLSID: e.CLSID})
				queue = append(queue, name)
				continue
			}
			if *limit -= e.Size; *limit < 0 {
				return nil, &diag.LimitError{Limit: "MaxTotalSize", Max: f.lim.MaxTotalSize}
			}
			b, err := f.stream(path + "/" + name)
			if err != nil {
				return nil, err
			}
			items = append(items, cfbio.Bytes(name, b))
		}
	}
	return items, nil
}
