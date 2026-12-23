// Package inspect finds the hidden and personal content of Word, Excel and
// PowerPoint documents, and removes it.
//
// Looking first, then removing:
//
//	found, err := inspect.InspectFile("report.docx")
//	if err != nil {
//		return err
//	}
//	fmt.Println(len(found.Findings))
//	if _, err := inspect.SanitizeFile("report.docx", "clean.docx"); err != nil {
//		return err
//	}
//
// [Inspect] reports what a file holds that its reader does not see.
// [Sanitize] removes it: it writes a new package, reads that package again and
// inspects it, and fails rather than return a file in which content it was to
// remove is still found. Parts nothing was removed from keep their bytes, and
// nothing in a file is run or fetched. A digital signature is dropped from a
// file that is changed, since it would no longer hold.
//
// What is not looked for includes text in white or tiny type, shapes covered
// by others, metadata inside pictures and the contents of embedded files,
// which are reported as embedded objects.
//
// The files are Office Open XML. Other formats are read through a
// [Converter]; the root package has one for every format the module reads.
package inspect

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/internal/stop"
)

// ErrNotVerified is returned by [Sanitize] when the written file still shows
// content of a category that was to be removed, with nothing to explain it.
var ErrNotVerified = errors.New("onedocument: the sanitised file failed verification")

// Finding is one place that holds content of a category.
type Finding struct {
	Category Category
	Part     string // the part name, such as "/word/comments.xml"
	Detail   string // what was found, without its content
	Count    int
}

// Converter reads a file that is not an Office Open XML package, such as a
// binary, RTF or OpenDocument file, into one. The converter of the root
// package reads every format the module reads.
type Converter interface {
	// Convert returns data, a file of format f, as a package of the same
	// family, with what the package does not hold of the file. It returns an error matching [diag.ErrUnsupported] for a format
	// it does not read.
	Convert(data []byte, f format.Format, lim diag.Limits) ([]byte, *diag.LossReport, error)
}

type config struct {
	lim      diag.Limits
	stop     *stop.Check // of work under a context
	conv     Converter
	only     []Category
	all      bool
	excluded []Category
}

// ContextConverter is a Converter that can be told to stop: the Context forms
// of [Inspect] and [Sanitize] hand it their context. A Converter without it
// runs to its end before they look at the context again.
type ContextConverter interface {
	Converter
	// ConvertContext is Convert that ends with the error of ctx once ctx is
	// done.
	ConvertContext(ctx context.Context, data []byte, f format.Format, lim diag.Limits) ([]byte, *diag.LossReport, error)
}

// Option configures [Inspect] and [Sanitize].
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits sets the resource limits; the default is the zero [diag.Limits].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithConverter reads inputs of other formats through conv. Without it they
// are refused.
func WithConverter(conv Converter) Option { return option(func(c *config) { c.conv = conv }) }

// Only makes [Sanitize] remove these categories and no others.
func Only(cats ...Category) Option {
	return option(func(c *config) { c.only = append([]Category{}, cats...) })
}

// All makes [Sanitize] remove every category that can be removed.
func All() Option { return option(func(c *config) { c.all = true }) }

// Except makes [Sanitize] leave these categories, whatever else is selected.
func Except(cats ...Category) Option {
	return option(func(c *config) { c.excluded = append(c.excluded, cats...) })
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		o.apply(&c)
	}
	return c
}

func (c *config) selected(cat Category) bool {
	switch {
	case slices.Contains(c.excluded, cat):
		return false
	case c.only != nil:
		return slices.Contains(c.only, cat)
	case c.all:
		return !cat.ReportOnly()
	}
	return cat.Default()
}

// input returns data as a package, converting it when a converter is set.
// open reads a package to be examined under the context of c.
func (c *config) open(pkg []byte) (*scrub.Doc, error) {
	d, err := scrub.Open(pkg, c.lim)
	if err != nil {
		return nil, err
	}
	d.Stop = c.stop
	return d, nil
}

func (c *config) input(ctx context.Context, data []byte) (pkg []byte, from format.Format, converted bool, losses *diag.LossReport, err error) {
	var convert scrub.Convert
	if with, ok := c.conv.(ContextConverter); ok {
		convert = func(data []byte, f format.Format, lim diag.Limits) ([]byte, *diag.LossReport, error) {
			return with.ConvertContext(ctx, data, f, lim)
		}
	} else if c.conv != nil {
		convert = c.conv.Convert
	}
	return scrub.Input(data, c.lim, convert)
}

// Inspection is what [Inspect] found.
type Inspection struct {
	Findings  []Finding
	Format    format.Format // the format of the input
	Converted bool          // the input was converted before it was examined
	// Losses is what the conversion did not carry over, or nil. What is named
	// there was not examined.
	Losses *diag.LossReport
	// Unexamined are the parts whose content is of a kind that is not read.
	Unexamined []string
}

// Inspect reports the hidden and personal content of a file. It changes
// nothing.
func Inspect(data []byte, opts ...Option) (*Inspection, error) {
	return InspectContext(context.Background(), data, opts...)
}

// InspectContext is [Inspect] that ends with the error of ctx once ctx is done.
func InspectContext(ctx context.Context, data []byte, opts ...Option) (*Inspection, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, err
	}
	found, err := c.inspect(ctx, data)
	if e := c.stop.Err(); e != nil {
		return nil, e
	}
	return found, err
}

func (c *config) inspect(ctx context.Context, data []byte) (*Inspection, error) {
	pkg, from, converted, losses, err := c.input(ctx, data)
	if err != nil {
		return nil, err
	}
	d, err := c.open(pkg)
	if err != nil {
		return nil, err
	}
	items, err := scan(d)
	if err != nil {
		return nil, err
	}
	return &Inspection{Findings: findings(items), Format: from, Converted: converted, Losses: losses, Unexamined: unexamined(d, items)}, nil
}

// InspectFile is [Inspect] on the file at path.
func InspectFile(path string, opts ...Option) (*Inspection, error) {
	return InspectFileContext(context.Background(), path, opts...)
}

// InspectFileContext is [InspectFile] under a context, as [InspectContext].
func InspectFileContext(ctx context.Context, path string, opts ...Option) (*Inspection, error) {
	data, err := readFile(path, opts)
	if err != nil {
		return nil, err
	}
	return InspectContext(ctx, data, opts...)
}

func readFile(path string, opts []Option) ([]byte, error) {
	lim := newConfig(opts).lim.WithDefaults()
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() > lim.MaxTotalSize {
		return nil, &diag.LimitError{Limit: "MaxTotalSize", Max: lim.MaxTotalSize}
	}
	return os.ReadFile(path)
}

// SanitizeFile is [Sanitize] from the file at src to the file at dst, which is
// replaced in one step and only when sanitising succeeds.
func SanitizeFile(src, dst string, opts ...Option) (*Report, error) {
	return SanitizeFileContext(context.Background(), src, dst, opts...)
}

// SanitizeFileContext is [SanitizeFile] under a context, as [SanitizeContext].
// Once ctx is done, dst is left as it was.
func SanitizeFileContext(ctx context.Context, src, dst string, opts ...Option) (*Report, error) {
	data, err := readFile(src, opts)
	if err != nil {
		return nil, err
	}
	out, report, err := SanitizeContext(ctx, data, opts...)
	if err != nil {
		return report, err
	}
	return report, replaceFile(dst, out)
}

func replaceFile(path string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Chmod(0o644); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
