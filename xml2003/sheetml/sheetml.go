// Package sheetml reads Excel 2003 XML (SpreadsheetML 2003) and converts it to
// a [spreadsheet.Workbook]. The format is read only.
//
// [Read] and [ReadBytes] convert in one call. [Parse] keeps the file as it
// was, as a tree of package markup, for what the conversion does not carry.
//
// The converted workbook keeps cells with their types and stored results,
// formulas (which the file writes in R1C1 notation) including array formulas,
// styles and named styles, column widths and row heights, merged cells, rich
// text, defined names with their scope, hidden sheets, views, page setup,
// protection, data validation, conditional formats, filters, comments, links
// and properties. Nothing is recalculated. What is not carried over is named
// in the loss report under one of these codes: cellStyleNames, comments,
// conditionalFormats, dataTables, externalLinks, filters, links,
// pivotTables, properties, settings, smartTags, unmapped, view.
//
// Values that the format does not allow are repaired or left out, each with a
// [diag.Defect] that gives its offset in the file.
//
// Memory is bounded by [diag.Limits.MaxCells], which counts the cells and rows
// written to the workbook, also those the file only names as a span of rows.
package sheetml

import (
	"io"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/spreadsheet"
	"recursiveai.org/go/onedocument/xml2003/internal/common"
)

// Namespaces of the format.
const (
	// Namespace is the namespace of the root element, Workbook.
	Namespace = "urn:schemas-microsoft-com:office:spreadsheet"
	nsExcel   = "urn:schemas-microsoft-com:office:excel"
)

type config struct {
	lim diag.Limits
	log *diag.Log
}

// Option configures reading.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// WithLimits bounds what reading may consume. The default is the zero
// [diag.Limits], which takes every default.
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithDefects adds the defects met while converting to log. Without it they
// are available only from [File.Defects].
func WithDefects(log *diag.Log) Option { return option(func(c *config) { c.log = log }) }

// File is a parsed Excel 2003 XML file. It may be used by several goroutines
// at once, except for [File.Workbook] and [File.Defects].
type File struct {
	data    []byte
	tree    *markup.Document
	cfg     config
	defects []diag.Defect
}

// Parse reads the XML of a file and checks that it is a SpreadsheetML 2003
// workbook. It retains data. The error matches [diag.ErrFormat] for input that
// is not well formed or has another root element, and [diag.ErrLimit] for
// input past a limit. A document type declaration is refused.
func Parse(data []byte, opts ...Option) (*File, error) {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	tree, err := common.Parse(data, Namespace, "Workbook", cfg.lim)
	if err != nil {
		return nil, err
	}
	return &File{data: data, tree: tree, cfg: cfg}, nil
}

// Bytes returns the file as it was read.
func (f *File) Bytes() []byte { return f.data }

// Root returns the Workbook element. Changing the tree changes what
// [File.Workbook] converts and not what [File.Bytes] returns.
func (f *File) Root() markup.Node { return f.tree.Root() }

// Defects returns what was repaired or left out by the last call of
// [File.Workbook].
func (f *File) Defects() []diag.Defect { return append([]diag.Defect(nil), f.defects...) }

// Workbook converts the file. Each call makes a new workbook and a new report
// of what it could not carry. The workbook is an XLSX: saving it writes one. A
// file without a worksheet is refused with [diag.ErrFormat], as a workbook
// needs one.
func (f *File) Workbook() (*spreadsheet.Workbook, *diag.LossReport, error) {
	c := common.NewConversion(f.cfg.lim)
	w, err := convert(c, f.tree.Root())
	f.defects = c.Log.Defects()
	for _, d := range f.defects {
		f.cfg.log.Add(d)
	}
	if err != nil {
		return nil, nil, err
	}
	return w, &c.Loss, nil
}

// ReadBytes converts an Excel 2003 XML file.
func ReadBytes(b []byte, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	f, err := Parse(b, opts...)
	if err != nil {
		return nil, nil, err
	}
	return f.Workbook()
}

// Read converts an Excel 2003 XML file of the given size.
func Read(r io.ReaderAt, size int64, opts ...Option) (*spreadsheet.Workbook, *diag.LossReport, error) {
	var cfg config
	for _, o := range opts {
		o.apply(&cfg)
	}
	b, err := common.ReadAll(r, size, cfg.lim)
	if err != nil {
		return nil, nil, err
	}
	return ReadBytes(b, opts...)
}
