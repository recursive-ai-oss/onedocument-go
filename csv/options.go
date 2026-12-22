package csv

import (
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
)

// Encoding is a character encoding of delimited text.
type Encoding uint8

// The encodings. AutoEncoding leaves the choice to the reader or writer.
const (
	AutoEncoding Encoding = iota
	UTF8
	UTF16LE
	UTF16BE
	Windows1252
	ISO88591 // Latin-1
	ASCII
)

var encodingNames = [...]string{"auto", "utf-8", "utf-16le", "utf-16be", "windows-1252", "iso-8859-1", "us-ascii"}

// String returns the IANA name of the encoding in lower case, or "auto".
func (e Encoding) String() string {
	if int(e) < len(encodingNames) {
		return encodingNames[e]
	}
	return "unknown"
}

// MaxRecordSize is the largest record read unless [diag.Limits] says
// otherwise through [WithMaxRecordSize].
const MaxRecordSize = 64 << 20

type config struct {
	delimiter  rune // 0: detect when reading, comma when writing
	quote      rune
	encoding   Encoding
	skipBlank  bool
	maxRecord  int
	lim        diag.Limits
	lineEnding string
	quoteAll   bool
	noEscape   bool
	noBOM      bool
	raw        bool
	header     bool
	sheetName  string
	values     ValueParser
}

// Option configures reading, writing and conversion. Each function says what
// it applies to; an option that does not apply is ignored.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

func newConfig(opts []Option) config {
	c := config{quote: '"', maxRecord: MaxRecordSize, lineEnding: "\r\n", sheetName: "Sheet1"}
	for _, o := range opts {
		o.apply(&c)
	}
	return c
}

// check refuses characters that cannot separate or quote fields.
func (c *config) check() error {
	bad := func(r rune) bool { return r == '\r' || r == '\n' || r == utf8.RuneError || !utf8.ValidRune(r) }
	if c.quote == 0 || bad(c.quote) || c.delimiter != 0 && (bad(c.delimiter) || c.delimiter == c.quote) {
		return diag.NewError(diag.ErrInvalid, "csv.invalid-option", diag.Location{},
			"the delimiter and the quote must be two different characters, neither a line break")
	}
	return nil
}

// WithDelimiter sets the character between fields. When reading, the default
// is to detect it among comma, semicolon, tab and pipe; when writing, comma.
func WithDelimiter(r rune) Option { return option(func(c *config) { c.delimiter = r }) }

// WithQuote sets the quote character; the default is '"'.
func WithQuote(r rune) Option { return option(func(c *config) { c.quote = r }) }

// WithEncoding sets the encoding. A byte-order mark in the input wins over it.
// Without either, input that is valid UTF-8 is read as UTF-8 and anything else
// as Windows-1252. The default for writing is UTF-8.
func WithEncoding(e Encoding) Option { return option(func(c *config) { c.encoding = e }) }

// SkipBlankLines drops empty lines when reading. By default an empty line is a
// record of one empty field, as Excel keeps it as an empty row.
func SkipBlankLines() Option { return option(func(c *config) { c.skipBlank = true }) }

// WithMaxRecordSize limits the memory one record may take when reading; the
// default is [MaxRecordSize].
func WithMaxRecordSize(n int) Option {
	return option(func(c *config) {
		if n > 0 {
			c.maxRecord = n
		}
	})
}

// WithLimits sets the limits of a workbook built by [ReadWorkbook].
func WithLimits(l diag.Limits) Option { return option(func(c *config) { c.lim = l }) }

// WithLineEnding sets what ends a written record; the default is "\r\n".
func WithLineEnding(s string) Option {
	return option(func(c *config) {
		if s == "\n" || s == "\r\n" || s == "\r" {
			c.lineEnding = s
		}
	})
}

// QuoteAll writes every field that is not empty in quotes. By default only
// fields that need them are quoted.
func QuoteAll() Option { return option(func(c *config) { c.quoteAll = true }) }

// AllowFormulas writes text as it is. By default a text field that starts with
// '=', '+', '-', '@', a tab or a carriage return is written quoted with an
// apostrophe in front, so that a spreadsheet opening the file does not run it.
func AllowFormulas() Option { return option(func(c *config) { c.noEscape = true }) }

// NoByteOrderMark leaves out the byte-order mark that UTF-8 and UTF-16 output
// otherwise starts with.
func NoByteOrderMark() Option { return option(func(c *config) { c.noBOM = true }) }

// Unformatted makes [WriteSheet] write stored values: numbers as the shortest
// text that reads back the same and dates as serial numbers. By default a cell
// is written as its number format shows it.
func Unformatted() Option { return option(func(c *config) { c.raw = true }) }

// WithHeader makes [ReadWorkbook] keep the first record as text.
func WithHeader() Option { return option(func(c *config) { c.header = true }) }

// SheetName names the worksheet [ReadWorkbook] makes; the default is "Sheet1".
func SheetName(name string) Option { return option(func(c *config) { c.sheetName = name }) }

// WithValues sets how [ReadWorkbook] types fields.
func WithValues(p ValueParser) Option { return option(func(c *config) { c.values = p }) }
