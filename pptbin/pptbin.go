// Package pptbin reads PowerPoint binary files ([MS-PPT]): the .ppt, .pps and
// .pot files of PowerPoint 97 to 2003. Writing them is not supported.
//
// Converting a .ppt file. The report says what was not carried over.
//
//	deck, report, err := pptbin.ReadFile("old.ppt")
//	if err != nil {
//		return err
//	}
//	fmt.Println(report.Losses())
//	if err := deck.SaveFile("new.pptx"); err != nil {
//		return err
//	}
//
// It has two layers. [Read] converts a file to a [presentation.Presentation]
// and says what the conversion could not carry. [Open] gives a [File], which
// shows the file's own structures: the streams, the chain of user edits, the
// persist object directory, the slide lists and the fonts.
//
// Files are read into memory. Damage is reported as defects where the rest of
// the file can still be read. Encrypted files open with [WithPassword]. Macros
// are never run; the VBA project is carried into the converted presentation as
// it is.
package pptbin

import (
	"bytes"
	"context"
	"io"
	"maps"
	"os"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/presentation"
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
// MaxPartSize bounds each stream of the compound file and each embedded
// storage, MaxParts the persist objects, slides and parts, and MaxTotalSize
// the converted presentation.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword gives the password of an encrypted file. Without one only the
// password PowerPoint uses by itself is tried.
func WithPassword(password string) Option {
	return option(func(c *config) { c.password = password })
}

// Size is a width and height in master units, 1/576 of an inch ([MS-PPT]
// 2.12.5).
type Size struct{ CX, CY int32 }

// UserEdit is one saving of the file ([MS-PPT] 2.3.3). Offsets are into the
// "PowerPoint Document" stream.
type UserEdit struct {
	Offset                 uint32
	OffsetLastEdit         uint32 // zero for the first edit
	OffsetPersistDirectory uint32
	DocumentPersistID      uint32
}

// MasterEntry is an entry of the list of main and title masters.
type MasterEntry struct {
	MasterID  uint32
	Title     bool // a title master
	persistID uint32
}

// SlideEntry is an entry of the list of slides.
type SlideEntry struct {
	SlideID   uint32
	MasterID  uint32 // the main or title master the slide follows
	NotesID   uint32 // zero without notes
	persistID uint32
	outline   []record // the text of the slide's placeholders
}

// NotesEntry is an entry of the list of notes slides.
type NotesEntry struct {
	NotesID   uint32
	SlideID   uint32
	persistID uint32
}

// File is a PowerPoint binary file that has been read. It may be used by
// several goroutines at once.
type File struct {
	claimed int // bytes of the objects the lists name
	lim     diag.Limits
	stop    *stop.Check // nil unless [ReadContext] is reading
	log     *diag.Log
	cfb     *cfbio.Reader

	stream   []byte // "PowerPoint Document"
	pictures []byte // "Pictures"

	streams   []string
	edits     []UserEdit
	persist   map[uint32]uint32 // identifier to offset
	document  []byte            // the data of the document container
	encrypted bool
	password  string            // as the caller gave it, when the file is encrypted
	summaries map[string][]byte // decrypted property set streams

	slideSize, notesSize    Size
	firstSlide              int
	notesMaster, handoutRef uint32

	fonts   []string
	masters []MasterEntry
	slides  []SlideEntry
	notes   []NotesEntry
	vbaRef  uint32
}

// Open reads the file of the given size in r. The whole of it that is used is
// read before Open returns, except document properties, which are read when
// converting.
//
// A file that is not a PowerPoint binary file fails with an error matching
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
	f := &File{stop: c.stop, lim: c.lim, log: diag.NewLog(c.lim.MaxDefects), cfb: compound, persist: map[uint32]uint32{}}
	for _, d := range compound.Defects() {
		f.log.Add(d)
	}
	for _, e := range compound.List("") {
		f.streams = append(f.streams, e.Name)
	}
	slices.Sort(f.streams)
	if !slices.Contains(f.streams, streamDocument) {
		return nil, formatError("ppt.no-document-stream", 0, "there is no PowerPoint Document stream: this is not a PowerPoint binary file")
	}
	if f.stream, err = compound.ReadFile(streamDocument); err != nil {
		return nil, err
	}
	var user []byte
	if slices.Contains(f.streams, streamUser) {
		if user, err = compound.ReadFile(streamUser); err != nil {
			return nil, err
		}
	}
	if slices.Contains(f.streams, streamPictures) {
		if f.pictures, err = compound.ReadFile(streamPictures); err != nil {
			return nil, err
		}
	}
	// CurrentUserAtom (2.3.2): the header token says whether the file is
	// encrypted.
	if len(user) >= 16 && le.Uint32(user[12:]) == encryptedToken {
		plain, err := officecrypt.DecryptBinary(r, size, c.password, officecrypt.WithLimits(c.lim))
		if err != nil {
			return nil, err
		}
		f.encrypted, f.summaries, f.password = true, plain.Streams, c.password
		if b, ok := plain.Streams[streamDocument]; ok {
			f.stream = b
		}
		if b, ok := plain.Streams[streamPictures]; ok {
			f.pictures = b
		}
	}
	if err := bounded(f.stream, c.lim, c.stop); err != nil {
		return nil, err
	}
	if err := f.readEdits(user); err != nil {
		return nil, err
	}
	if err := f.readDocument(); err != nil {
		return nil, err
	}
	return f, nil
}

// bounded holds the records of the document stream to the limits, those inside
// containers included, before anything is made from them.
func bounded(stream []byte, lim diag.Limits, check *stop.Check) error {
	n := 0
	for stack := [][]byte{stream}; len(stack) > 0; {
		b := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for r := range officeart.Records(b) {
			if err := check.Step(); err != nil {
				return err
			}
			if n++; n > lim.MaxRecordCount {
				return &diag.LimitError{Limit: "MaxRecordCount", Max: int64(lim.MaxRecordCount)}
			}
			// A container is as large as what it holds, which is checked itself.
			if r.Container() {
				stack = append(stack, r.Data)
			} else if len(r.Data) > lim.MaxRecordSize {
				return &diag.LimitError{Limit: "MaxRecordSize", Max: int64(lim.MaxRecordSize)}
			}
		}
	}
	return nil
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

// Read converts the file of the given size in r to a presentation. The report
// lists what the conversion dropped or approximated; damage is in the
// presentation's Defects. The errors are those of [Open].
func Read(r io.ReaderAt, size int64, opts ...Option) (*presentation.Presentation, *diag.LossReport, error) {
	return ReadContext(context.Background(), r, size, opts...)
}

// ReadContext is [Read] that ends with the error of ctx once ctx is done. What
// it returns does not depend on ctx.
func ReadContext(ctx context.Context, r io.ReaderAt, size int64, opts ...Option) (*presentation.Presentation, *diag.LossReport, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	f, err := open(r, size, c)
	if err != nil {
		return stop.Result[*presentation.Presentation](c.stop, nil, nil, err)
	}
	p, loss, err := f.Presentation()
	return stop.Result(c.stop, p, loss, err)
}

// ReadBytes is [Read] of a file held in memory.
func ReadBytes(b []byte, opts ...Option) (*presentation.Presentation, *diag.LossReport, error) {
	return ReadContext(context.Background(), bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadBytesContext is [ReadBytes] under a context, as [ReadContext].
func ReadBytesContext(ctx context.Context, b []byte, opts ...Option) (*presentation.Presentation, *diag.LossReport, error) {
	return ReadContext(ctx, bytes.NewReader(b), int64(len(b)), opts...)
}

// ReadFile is [Read] of the file at path.
func ReadFile(path string, opts ...Option) (*presentation.Presentation, *diag.LossReport, error) {
	return ReadFileContext(context.Background(), path, opts...)
}

// ReadFileContext is [ReadFile] under a context, as [ReadContext].
func ReadFileContext(ctx context.Context, path string, opts ...Option) (*presentation.Presentation, *diag.LossReport, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return ReadBytesContext(ctx, b, opts...)
}

// Streams returns the names of the streams and storages at the root of the
// compound file, sorted.
func (f *File) Streams() []string { return slices.Clone(f.streams) }

// Encrypted reports whether the file was encrypted.
func (f *File) Encrypted() bool { return f.encrypted }

// Defects returns what was wrong with the file and was repaired or left out
// while opening it.
func (f *File) Defects() []diag.Defect { return f.log.Defects() }

// UserEdits returns the savings of the file, the newest first.
func (f *File) UserEdits() []UserEdit { return slices.Clone(f.edits) }

// Persist returns the persist object directory: for each identifier the offset
// that the newest edit naming it gives.
func (f *File) Persist() map[uint32]uint32 { return maps.Clone(f.persist) }

// SlideSize returns the size of the slides.
func (f *File) SlideSize() Size { return f.slideSize }

// NotesSize returns the size of the notes and handout pages.
func (f *File) NotesSize() Size { return f.notesSize }

// FirstSlideNumber returns the number shown on the first slide.
func (f *File) FirstSlideNumber() int { return f.firstSlide }

// Fonts returns the names of the fonts, in the order the text refers to them.
func (f *File) Fonts() []string { return slices.Clone(f.fonts) }

// Masters returns the list of main and title masters.
func (f *File) Masters() []MasterEntry { return slices.Clone(f.masters) }

// Slides returns the list of slides in presentation order.
func (f *File) Slides() []SlideEntry { return slices.Clone(f.slides) }

// Notes returns the list of notes slides.
func (f *File) Notes() []NotesEntry { return slices.Clone(f.notes) }

// HasVBA reports whether the file names a VBA project that holds macros.
func (f *File) HasVBA() bool { return f.vbaRef != 0 }

func (f *File) defect(code string, sev diag.Severity, offset int, msg string) {
	f.log.Add(diag.Defect{Code: code, Severity: sev, Message: msg, Location: diag.At(streamDocument, int64(offset))})
}

func formatError(code string, offset int, msg string) error {
	return diag.NewError(diag.ErrFormat, code, diag.At(streamDocument, int64(offset)), msg)
}
