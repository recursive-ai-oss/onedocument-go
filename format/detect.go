package format

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/cfbio"
	"recursiveai.org/go/onedocument/internal/xmltok"
	"recursiveai.org/go/onedocument/internal/zipio"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Info is what [Detect] finds.
type Info struct {
	// Format is Unknown for an encrypted Office Open XML file, whose format
	// cannot be seen without the password.
	Format Format
	// Flat reports Flat OPC, the single-file XML form of an Office Open XML
	// package.
	Flat bool
	// Encrypted reports a compound file that wraps an encrypted Office Open
	// XML package.
	Encrypted bool
	// Legacy reports an XLS file in the BIFF2 to BIFF5 layout of Excel 95 and
	// earlier rather than BIFF8.
	Legacy bool
}

// Exact returns the format of the file in the form it is in: FlatDOCX,
// FlatXLSX or FlatPPTX for Flat OPC, XLSLegacy for an old XLS, and otherwise
// [Info.Format].
func (i Info) Exact() Format {
	switch {
	case i.Flat:
		return i.Format.Flat()
	case i.Legacy:
		return XLSLegacy
	}
	return i.Format
}

const prefixLen = 4096

func unrecognised() error {
	return diag.NewError(diag.ErrFormat, "format.unrecognised", diag.Location{}, "the content is not in a known format")
}

// Detect tells the format of a file from its content, reading a short prefix
// and, for containers, the few things needed to name what they hold.
//
// Content that is not recognised, including a container too damaged to name, is
// an error matching [diag.ErrFormat]. A container that exceeds a limit is an
// error matching [diag.ErrLimit], so that a bomb is not mistaken for junk.
// Delimited text is recognised when its first lines, at least two, hold the
// same number of tabs, commas or semicolons; Markdown and plain text never are.
func Detect(r io.ReaderAt, size int64, lim diag.Limits) (Info, error) {
	head := make([]byte, min(max(size, 0), prefixLen))
	if n, err := r.ReadAt(head, 0); n < len(head) {
		return Info{}, err
	}
	var info Info
	var err error
	switch {
	case bytes.HasPrefix(head, []byte("PK")):
		info, err = zipFormat(r, size, lim)
	case bytes.HasPrefix(head, []byte(cfbio.Magic)):
		info, err = compoundFormat(r, size, lim)
	case signature(head) != Unknown:
		info.Format = signature(head)
	case isBIFF(head):
		// Only BIFF8 has the version 0x0600 in its BOF record.
		info = Info{Format: XLS, Legacy: binary.LittleEndian.Uint16(head[4:]) != 0x0600}
	default:
		info, err = textFormat(r, size, head, lim)
	}
	if err != nil {
		return Info{}, err
	}
	if info.Format == Unknown && !info.Encrypted {
		return Info{}, unrecognised()
	}
	return info, nil
}

// DetectBytes is [Detect] for a file held in memory, with the default limits.
func DetectBytes(b []byte) (Info, error) {
	return Detect(bytes.NewReader(b), int64(len(b)), diag.Limits{})
}

// quiet drops the errors that only mean "this is not that format".
func quiet(err error) error {
	if errors.Is(err, diag.ErrFormat) || errors.Is(err, diag.ErrUnsupported) {
		return nil
	}
	return err
}

func compoundFormat(r io.ReaderAt, size int64, lim diag.Limits) (Info, error) {
	entries, err := cfbio.RootEntries(r, size, lim)
	if err != nil {
		return Info{}, quiet(err)
	}
	has := map[string]bool{}
	for _, e := range entries {
		if !e.Storage {
			has[strings.ToLower(e.Name)] = true
		}
	}
	switch {
	case has["encryptedpackage"] && has["encryptioninfo"]:
		return Info{Encrypted: true}, nil
	case has["worddocument"]:
		return Info{Format: DOC}, nil
	case has["workbook"]:
		return Info{Format: XLS}, nil
	case has["book"]:
		return Info{Format: XLS, Legacy: true}, nil
	case has["powerpoint document"]:
		return Info{Format: PPT}, nil
	}
	return Info{}, nil
}

// signature recognises the binary formats that start with fixed bytes.
func signature(head []byte) Format {
	s := string(head[:min(len(head), 12)])
	switch {
	case strings.HasPrefix(s, "%PDF-"):
		return PDF
	case strings.HasPrefix(s, "\x89PNG\r\n\x1a\n"):
		return PNG
	case strings.HasPrefix(s, "\xFF\xD8\xFF"):
		return JPEG
	case strings.HasPrefix(s, "II*\x00"), strings.HasPrefix(s, "MM\x00*"):
		return TIFF
	case len(s) == 12 && s[:4] == "RIFF" && s[8:] == "WEBP":
		return WebP
	}
	return Unknown
}

// isBIFF recognises a workbook stream stored as a bare file, as BIFF2 to BIFF4
// were: it starts with a BOF record.
func isBIFF(head []byte) bool {
	if len(head) < 8 {
		return false
	}
	id, length := binary.LittleEndian.Uint16(head), binary.LittleEndian.Uint16(head[2:])
	switch id {
	case 0x0009:
		return length == 4
	case 0x0209, 0x0409:
		return length == 6
	case 0x0809:
		return length == 8 || length == 16
	}
	return false
}

func byMainPart(p *opc.Package) Format {
	main := p.MainPart()
	if main == nil {
		return Unknown
	}
	for f, row := range table {
		if row.main != "" && strings.EqualFold(row.main, main.ContentType()) {
			return Format(f)
		}
	}
	return Unknown
}

func byODFType(media string, flat bool) Format {
	kind, ok := strings.CutPrefix(strings.TrimSpace(media), odf)
	if !ok {
		return Unknown
	}
	var f Format
	kind, template := strings.CutSuffix(kind, "-template")
	switch kind {
	case "text":
		f = ODT
	case "spreadsheet":
		f = ODS
	case "presentation":
		f = ODP
	default:
		return Unknown
	}
	switch {
	case flat:
		f += FODT - ODT
	case template:
		f += OTT - ODT
	}
	return f
}

func zipFormat(r io.ReaderAt, size int64, lim diag.Limits) (Info, error) {
	zr, err := zipio.NewReader(r, size, lim)
	if err != nil {
		return Info{}, quiet(err)
	}
	entries := map[string]*zipio.Entry{}
	for _, e := range zr.Entries() {
		if _, ok := entries[e.Name]; !ok {
			entries[e.Name] = e
		}
	}
	if e := entries["mimetype"]; e != nil {
		if e.Size > 256 {
			return Info{}, nil
		}
		data, err := e.ReadAll()
		return Info{Format: byODFType(string(data), false)}, quiet(err)
	}
	p, err := opc.Open(r, size, opc.WithLimits(lim))
	if err == nil {
		return Info{Format: byMainPart(p)}, nil
	}
	if e := entries["META-INF/manifest.xml"]; e != nil {
		return manifestFormat(e, lim)
	}
	return Info{}, quiet(err)
}

const manifestNamespace = "urn:oasis:names:tc:opendocument:xmlns:manifest:1.0"

// manifestFormat names an OpenDocument package that lacks its mimetype entry
// from the type its manifest gives the document itself.
func manifestFormat(e *zipio.Entry, lim diag.Limits) (Info, error) {
	f, err := e.Open()
	if err != nil {
		return Info{}, quiet(err)
	}
	defer f.Close()
	x := markup.NewReader(f, markup.WithLimits(lim))
	for {
		ev, err := x.Next()
		if err == io.EOF {
			return Info{}, nil
		}
		if err != nil {
			return Info{}, quiet(err)
		}
		if ev == markup.StartElement && x.Is(manifestNamespace, "file-entry") {
			if path, _ := x.Attr(manifestNamespace, "full-path"); string(path) == "/" {
				media, _ := x.Attr(manifestNamespace, "media-type")
				return Info{Format: byODFType(string(media), false)}, nil
			}
		}
	}
}

// decodePrefix returns the start of a file as UTF-8 without a byte order mark,
// or nil if it is not text.
func decodePrefix(head []byte, whole bool) []byte {
	enc, bom := xmltok.Detect(head)
	text := head[bom:]
	switch enc {
	case xmltok.UTF32:
		return nil
	case xmltok.UTF16LE, xmltok.UTF16BE:
		out, n, ok := xmltok.DecodeUTF16(text[:len(text)&^1], enc)
		// A surrogate pair may be cut by the end of the prefix.
		if !ok && (whole || n < len(text)-4) {
			return nil
		}
		text = out
	}
	for i := 0; i < len(text); {
		c := text[i]
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
			return nil
		}
		if c < utf8.RuneSelf {
			i++
			continue
		}
		r, n := utf8.DecodeRune(text[i:])
		if r == utf8.RuneError && n == 1 {
			if !whole && !utf8.FullRune(text[i:]) {
				return text[:i]
			}
			return nil
		}
		i += n
	}
	return text
}

func textFormat(r io.ReaderAt, size int64, head []byte, lim diag.Limits) (Info, error) {
	whole := int64(len(head)) == size
	text := decodePrefix(head, whole)
	trimmed := bytes.TrimLeft(text, " \t\r\n")
	switch {
	case bytes.HasPrefix(trimmed, []byte(`{\rtf`)):
		return Info{Format: RTF}, nil
	// HTML is told first: it need not be well-formed XML, and unclosed tags
	// must not count against the XML depth limit.
	case isHTML(trimmed), text == nil && isHTML(head):
		// A page in a legacy encoding is not UTF-8, but its tags are ASCII.
		return Info{Format: HTML}, nil
	case bytes.HasPrefix(trimmed, []byte("<")):
		return xmlFormat(r, size, lim)
	}
	return Info{Format: delimited(text, whole)}, nil
}

// xmlFormat names an XML file by its root element.
func xmlFormat(r io.ReaderAt, size int64, lim diag.Limits) (Info, error) {
	x := markup.NewReader(io.NewSectionReader(r, 0, size), markup.WithLimits(lim))
	for {
		ev, err := x.Next()
		if err != nil {
			return Info{}, quiet(err)
		}
		if ev == markup.StartElement {
			break
		}
	}
	local := string(x.Local())
	switch {
	case local == "package" && x.Space() == "http://schemas.microsoft.com/office/2006/xmlPackage":
		p, err := opc.Open(r, size, opc.WithLimits(lim))
		if err != nil {
			return Info{}, quiet(err)
		}
		return Info{Format: byMainPart(p), Flat: true}, nil
	case local == "document" && x.Space() == "urn:oasis:names:tc:opendocument:xmlns:office:1.0":
		media, _ := x.Attr("urn:oasis:names:tc:opendocument:xmlns:office:1.0", "mimetype")
		return Info{Format: byODFType(string(media), true)}, nil
	case local == "wordDocument" && x.Space() == "http://schemas.microsoft.com/office/word/2003/wordml":
		return Info{Format: WordML2003}, nil
	case local == "Workbook" && x.Space() == "urn:schemas-microsoft-com:office:spreadsheet":
		return Info{Format: SpreadsheetML2003}, nil
	case local == "svg" && x.Space() == "http://www.w3.org/2000/svg":
		return Info{Format: SVG}, nil
	case strings.EqualFold(local, "html"):
		return Info{Format: HTML}, nil
	}
	return Info{}, nil
}

var htmlStarts = []string{"<!doctype html", "<html", "<head", "<body", "<p", "<div", "<table", "<ul", "<ol",
	"<h1", "<h2", "<h3", "<h4", "<h5", "<h6", "<title", "<meta"}

func isHTML(text []byte) bool {
	for {
		text = bytes.TrimLeft(text, " \t\r\n\f")
		rest, ok := bytes.CutPrefix(text, []byte("<!--"))
		if !ok {
			break
		}
		_, text, ok = bytes.Cut(rest, []byte("-->"))
		if !ok {
			return false
		}
	}
	for _, s := range htmlStarts {
		if len(text) > len(s) && bytes.EqualFold(text[:len(s)], []byte(s)) {
			switch text[len(s)] {
			case ' ', '\t', '\r', '\n', '\f', '>', '/':
				return true
			}
		}
	}
	return false
}

// delimited looks for records, at most twenty, that all hold the same number
// of one delimiter outside double quotes.
func delimited(text []byte, whole bool) Format {
	for _, delimiter := range []byte{'\t', ',', ';'} {
		count, want, records, pending := 0, 0, 0, false
		quoted, same := false, true
		end := func() {
			if records == 0 {
				want = count
			}
			same = same && count == want
			records++
			count, pending = 0, false
		}
		for i := 0; i < len(text) && records < 20 && same; i++ {
			switch c := text[i]; {
			case c == '"':
				quoted = !quoted
				pending = true
			case quoted:
			case c == '\n':
				end()
			case c == delimiter:
				count++
				pending = true
			case c != '\r':
				pending = true
			}
		}
		if whole && pending && !quoted && records < 20 && same {
			end()
		}
		if same && records >= 2 && want > 0 {
			if delimiter == '\t' {
				return TSV
			}
			return CSV
		}
	}
	return Unknown
}
