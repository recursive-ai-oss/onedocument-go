package vba

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"os"

	"recursiveai.org/go/onedocument/internal/hubsave"
	"recursiveai.org/go/onedocument/internal/unseal"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/atomicfile"
	"recursiveai.org/go/onedocument/officecrypt"
	"recursiveai.org/go/onedocument/ole"
	"recursiveai.org/go/onedocument/opc"
)

type config struct {
	lim      diag.Limits
	password string
}

// Option configures the functions that read a project.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
// MaxRecords bounds the modules and the references, MaxPartSize one stream and
// MaxTotalSize what a project decompresses to.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithPassword opens an encrypted OOXML file, which is written back encrypted
// with it unless a save says otherwise.
func WithPassword(password string) Option { return option(func(c *config) { c.password = password }) }

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	c.lim = c.lim.WithDefaults()
	return c
}

type host uint8

const (
	packageHost host = iota
	wordHost
	excelHost
	powerPointHost
	bareHost // a compound file that is the project itself
)

// File is a file that may hold a VBA project: OOXML, XLSB, a binary Word,
// Excel or PowerPoint file, or the compound file of a vbaProject.bin part.
// Macros are never run.
type File struct {
	lim        diag.Limits
	host       host
	pkg        *opc.Package
	cf         *ole.File
	ppt        *presentation
	project    *Project
	defects    []diag.Defect
	protection *officecrypt.Protection // of an encrypted OOXML file
}

// OpenBytes is [Open] on a file held in memory. The bytes must not change
// while the File is used.
func OpenBytes(b []byte, opts ...Option) (*File, error) {
	c := newConfig(opts)
	if int64(len(b)) > c.lim.MaxTotalSize {
		return nil, &diag.LimitError{Limit: "MaxTotalSize", Max: c.lim.MaxTotalSize}
	}
	f := &File{lim: c.lim}
	if !bytes.HasPrefix(b, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}) {
		return f, f.openPackage(b)
	}
	cf, err := ole.OpenBytes(b, ole.WithLimits(c.lim))
	if err != nil {
		return nil, err
	}
	has := func(name string) bool { _, ok := cf.Stat(name); return ok }
	switch {
	case has("/EncryptedPackage"):
		plain, err := officecrypt.DecryptBytes(b, c.password, officecrypt.WithLimits(c.lim))
		if err != nil {
			return nil, err
		}
		f.protection = officecrypt.NewProtection(c.password)
		return f, f.openPackage(plain)
	case has("/WordDocument"):
		f.host = wordHost
	case has("/Workbook"), has("/Book"):
		f.host = excelHost
	case has("/PowerPoint Document"):
		f.host = powerPointHost
	case hasProject(cf, ""):
		f.host = bareHost
	default:
		return nil, diag.NewError(diag.ErrUnsupported, "unsupported.vba-file", diag.Location{}, "not a kind of file that holds a VBA project")
	}
	f.cf = cf
	return f, f.read()
}

func (f *File) openPackage(b []byte) error {
	pkg, err := opc.OpenBytes(b, opc.WithLimits(f.lim))
	if err != nil {
		return err
	}
	f.pkg, f.host = pkg, packageHost
	f.project, f.defects, err = readPackage(pkg, f.lim)
	return err
}

// Open reads a file of size bytes from r, told apart by its content.
func Open(r io.ReaderAt, size int64, opts ...Option) (*File, error) {
	c := newConfig(opts)
	if size > c.lim.MaxTotalSize {
		return nil, &diag.LimitError{Limit: "MaxTotalSize", Max: c.lim.MaxTotalSize}
	}
	b, err := io.ReadAll(io.NewSectionReader(r, 0, max(size, 0)))
	if err != nil {
		return nil, err
	}
	return OpenBytes(b, opts...)
}

// OpenFile is [Open] on the file at path.
func OpenFile(path string, opts ...Option) (*File, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	return Open(file, info.Size(), opts...)
}

// storage is where a binary file keeps its project as a storage.
func (f *File) storage() string {
	switch f.host {
	case wordHost:
		return docStorage
	case bareHost:
		return ""
	}
	return xlsStorage
}

// read reads the project of a binary file.
func (f *File) read() error {
	f.project, f.ppt, f.defects = nil, nil, f.cf.Defects()
	source, root := f.cf, f.storage()
	if f.host == powerPointHost {
		ppt, err := readPresentation(f.cf, f.lim)
		if err != nil {
			return err
		}
		if f.ppt = ppt; ppt != nil && ppt.source != nil {
			source, root = ppt.source, ""
		}
	}
	p, err := readProject(source, root, f.lim)
	if err != nil || p == nil {
		return err
	}
	f.project = p
	var signed bool
	switch f.host {
	case wordHost:
		var u *stwUser
		if u, err = readStwUser(f.cf, f.lim); u != nil {
			for _, k := range wordVariables {
				if len(u.valuesOf(k.name)) > 0 {
					p.addSignature(k.kind)
				}
			}
		}
	case excelHost, powerPointHost:
		signed, err = summarySignature(f.cf, f.lim, false)
	}
	if signed {
		p.addSignature(LegacySignature)
	}
	f.defects = append(f.defects, p.defects...)
	return err
}

// Project returns the file's project, or nil when it has none. It is the same
// value on each call: change it and pass it to [File.SetProject].
func (f *File) Project() *Project { return f.project }

// Defects returns what was wrong with the file as far as its project goes.
func (f *File) Defects() []diag.Defect { return f.defects }

// Format returns the format of the file, or [format.Unknown] for a project on
// its own.
func (f *File) Format() format.Format {
	switch f.host {
	case wordHost:
		return format.DOC
	case excelHost:
		return format.XLS
	case powerPointHost:
		return format.PPT
	case packageHost:
		if main := f.pkg.MainPart(); main != nil {
			for _, t := range mainTypes {
				switch main.ContentType() {
				case t.with:
					return t.withForm
				case t.without:
					return t.withoutForm
				}
			}
		}
	}
	return format.Unknown
}

var errEncrypted = diag.NewError(diag.ErrUnsupported, "encryption.vba-encrypted", diag.Location{}, "the file is encrypted; decrypt it first")

// SetProject writes p as the file's project, in place of the one there or as a
// new one, and removes the signatures of the old one, which no longer hold: the
// report then says so. See [Project.Compound]
// for what is written and [SetPackage] for packages. An encrypted binary file
// is refused. The application expects the project's document modules to match
// the document, which is the caller's part when adding a project.
func (f *File) SetProject(p *Project) (*diag.LossReport, error) {
	// Read before the write: afterwards the signatures are gone.
	signed := f.project != nil && len(f.project.Signatures) > 0
	report := &diag.LossReport{}
	if f.host == packageHost {
		report, err := SetPackage(f.pkg, p)
		if err != nil {
			return nil, err
		}
		if signed && len(report.Losses()) == 0 {
			signatureLost(report)
		}
		f.project, f.defects, err = readPackage(f.pkg, f.lim)
		return report, err
	}
	project, err := p.Compound()
	if err != nil {
		return nil, err
	}
	switch f.host {
	case bareHost:
		f.cf = project
		if signed {
			signatureLost(report)
		}
		return report, f.read()
	case wordHost:
		if encrypted, err := wordEncrypted(f.cf, f.lim); err != nil || encrypted {
			return nil, cmp.Or[error](err, errEncrypted)
		}
		if err := graft(f.cf, docStorage, project); err != nil {
			return nil, err
		}
		err = removeWordSignatures(f.cf, f.lim)
	case excelHost:
		if err := workbookRecords(f.cf, f.lim, true); err != nil {
			return nil, err
		}
		err = graft(f.cf, xlsStorage, project)
	case powerPointHost:
		if f.ppt == nil {
			return nil, diag.NewError(diag.ErrFormat, "vba.no-presentation", diag.Location{}, "there is no presentation stream")
		}
		if _, loose := f.cf.Stat(xlsStorage); loose && len(f.ppt.projects) == 0 {
			err = graft(f.cf, xlsStorage, project)
			break
		}
		var b bytes.Buffer
		if _, err := project.WriteTo(&b); err != nil {
			return nil, err
		}
		if err := f.ppt.set(f.cf, b.Bytes()); err != nil {
			return nil, err
		}
		f.cf.Remove(xlsStorage)
	}
	if err == nil && f.host != wordHost {
		_, err = summarySignature(f.cf, f.lim, true)
	}
	if err != nil {
		return nil, err
	}
	if signed {
		signatureLost(report)
	}
	return report, f.read()
}

// Report says what [File.Remove] or [RemoveFromPackage] did.
type Report struct {
	HadProject bool
	// Source and Output are the formats before and after.
	Source, Output format.Format
	// Modules names the modules removed.
	Modules []string
	// Signatures are the signatures removed with the project.
	Signatures []SignatureKind
	// NotDone lists what is left that a reader of the report might expect to
	// be gone, or what else changed.
	NotDone []diag.Loss
}

func (r *Report) describe(p *Project) {
	for _, m := range p.Modules {
		r.Modules = append(r.Modules, m.Name)
	}
	r.Signatures = p.Signatures
}

func (r *Report) leave(code, msg string) {
	r.NotDone = append(r.NotDone, diag.Loss{Code: code, Kind: diag.Omitted, Message: msg, Count: 1})
}

// Remove takes the project out of the file, with its signature. Everything
// else is kept: a binary Word file keeps the key and toolbar settings that
// name macros, which then name nothing. A file without a project is left as it
// is. An encrypted binary file, and a project on its own, are refused.
func (f *File) Remove() (*Report, error) {
	if f.host == packageHost {
		report, err := RemoveFromPackage(f.pkg, WithLimits(f.lim))
		if err != nil {
			return nil, err
		}
		f.project, f.defects = nil, nil
		return report, nil
	}
	if f.host == bareHost {
		return nil, diag.NewError(diag.ErrUnsupported, "unsupported.vba-bare-project", diag.Location{}, "the file is nothing but the project")
	}
	_, stored := f.cf.Stat(f.storage())
	if f.ppt != nil {
		stored = stored || len(f.ppt.projects) > 0
	}
	report := &Report{HadProject: stored, Source: f.Format(), Output: f.Format()}
	if !stored {
		return report, nil
	}
	if f.project != nil {
		report.describe(f.project)
	}
	var err error
	switch f.host {
	case wordHost:
		if encrypted, err := wordEncrypted(f.cf, f.lim); err != nil || encrypted {
			return nil, cmp.Or[error](err, errEncrypted)
		}
		err = removeWordSignatures(f.cf, f.lim)
	case excelHost:
		err = workbookRecords(f.cf, f.lim, false)
	case powerPointHost:
		if f.ppt != nil {
			err = f.ppt.remove(f.cf)
		}
	}
	if err != nil {
		return nil, err
	}
	if _, err := summarySignature(f.cf, f.lim, true); err != nil {
		return nil, err
	}
	f.cf.Remove(f.storage())
	return report, f.read()
}

// WriteTo writes the file. One that has not been changed is written as it was
// read, except that an encrypted file is encrypted anew, with fresh salts.
func (f *File) WriteTo(w io.Writer) (int64, error) {
	return f.WriteToContext(context.Background(), w)
}

// WriteToContext is [File.WriteTo], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func (f *File) WriteToContext(ctx context.Context, w io.Writer) (int64, error) {
	if f.host == packageHost {
		return hubsave.Write(ctx, atomicfile.Writer(ctx, w), f.protection, f.pkg.Flat(), f.pkg.WriteTo)
	}
	return f.cf.WriteTo(atomicfile.Writer(ctx, w))
}

// SaveFile writes the file to path, through a temporary file that is renamed
// over it. A file opened with a password is encrypted with it, unless the
// options say otherwise: [officecrypt.WithEncryption] or
// [officecrypt.WithoutEncryption], which apply to OOXML files.
func (f *File) SaveFile(path string, opts ...officecrypt.SaveOption) error {
	return f.SaveFileContext(context.Background(), path, opts...)
}

// SaveFileContext is [File.SaveFile], abandoned with the error of ctx when ctx is
// done. An existing file is then left as it was, and no temporary file
// remains.
func (f *File) SaveFileContext(ctx context.Context, path string, opts ...officecrypt.SaveOption) error {
	if f.host == packageHost {
		return hubsave.File(ctx, path, f.pkg, officecrypt.Resolve(f.protection, opts...), f.pkg.Flat())
	}
	if err := unseal.Refuse(officecrypt.Resolve(nil, opts...), "a file of this kind"); err != nil {
		return err
	}
	return atomicfile.Write(ctx, path, nil, func(w io.Writer) error {
		_, err := f.WriteTo(w)
		return err
	})
}
