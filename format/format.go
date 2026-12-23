// Package format names the file formats this module deals with and tells which
// one a file is: [Detect] reads its content and never looks at its name, and
// [ByExtension] answers for a name.
//
// Telling what a file is:
//
//	data, err := os.ReadFile("report.docx")
//	if err != nil {
//		return err
//	}
//	info, err := format.DetectBytes(data)
//	if err != nil {
//		return err
//	}
//	fmt.Println(info.Format)
package format

import (
	"iter"
	"slices"
	"strings"
)

// Format is a file format.
type Format uint8

// The formats. Unknown is the zero value.
const (
	Unknown Format = iota
	DOCX
	DOCM
	DOTX
	DOTM
	DOC // Word 6 to 2003 binary
	WordML2003
	XLSX
	XLSM
	XLTX
	XLTM
	XLAM
	XLSB
	XLS // BIFF2 to BIFF8
	SpreadsheetML2003
	PPTX
	PPTM
	POTX
	POTM
	PPSX
	PPSM
	PPAM
	PPT // PowerPoint 97 to 2003 binary
	RTF
	ODT
	ODS
	ODP
	FODT
	FODS
	FODP
	CSV
	TSV
	HTML
	// Markdown cannot be told from plain text, so [Detect] never reports it.
	Markdown
	OTT // OpenDocument templates
	OTS
	OTP
	// The formats below are told apart so that a file can be named for what
	// it is; none of them is read as a document.
	PDF
	PNG
	JPEG
	TIFF
	WebP
	SVG
	// The Flat OPC forms of DOCX, XLSX and PPTX: the package as one XML file.
	FlatDOCX
	FlatXLSX
	FlatPPTX
	// XLSLegacy is XLS in the BIFF2 to BIFF5 layout of Excel 95 and earlier.
	XLSLegacy
	// Text is plain text, which [Detect] never reports.
	Text
)

// Kind is the family of documents a format holds.
type Kind uint8

// The kinds. KindUnknown is the kind of Unknown and of formats such as HTML
// that more than one family reads.
const (
	KindUnknown Kind = iota
	Document
	Spreadsheet
	Presentation
)

// String returns "word", "spreadsheet", "presentation" or "unknown".
func (k Kind) String() string {
	switch k {
	case Document:
		return "word"
	case Spreadsheet:
		return "spreadsheet"
	case Presentation:
		return "presentation"
	}
	return "unknown"
}

const (
	ooxml = "application/vnd.openxmlformats-officedocument."
	ms    = "application/vnd.ms-"
	odf   = "application/vnd.oasis.opendocument."
)

var table = [...]struct {
	name, media string
	kind        Kind
	// main is the content type of the main part of an Office Open XML package.
	main string
}{
	Unknown:           {name: "unknown"},
	DOCX:              {"docx", ooxml + "wordprocessingml.document", Document, ooxml + "wordprocessingml.document.main+xml"},
	DOCM:              {"docm", ms + "word.document.macroEnabled.12", Document, ms + "word.document.macroEnabled.main+xml"},
	DOTX:              {"dotx", ooxml + "wordprocessingml.template", Document, ooxml + "wordprocessingml.template.main+xml"},
	DOTM:              {"dotm", ms + "word.template.macroEnabled.12", Document, ms + "word.template.macroEnabledTemplate.main+xml"},
	DOC:               {"doc", "application/msword", Document, ""},
	WordML2003:        {"xml", "application/xml", Document, ""},
	XLSX:              {"xlsx", ooxml + "spreadsheetml.sheet", Spreadsheet, ooxml + "spreadsheetml.sheet.main+xml"},
	XLSM:              {"xlsm", ms + "excel.sheet.macroEnabled.12", Spreadsheet, ms + "excel.sheet.macroEnabled.main+xml"},
	XLTX:              {"xltx", ooxml + "spreadsheetml.template", Spreadsheet, ooxml + "spreadsheetml.template.main+xml"},
	XLTM:              {"xltm", ms + "excel.template.macroEnabled.12", Spreadsheet, ms + "excel.template.macroEnabled.main+xml"},
	XLAM:              {"xlam", ms + "excel.addin.macroEnabled.12", Spreadsheet, ms + "excel.addin.macroEnabled.main+xml"},
	XLSB:              {"xlsb", ms + "excel.sheet.binary.macroEnabled.12", Spreadsheet, ms + "excel.sheet.binary.macroEnabled.main"},
	XLS:               {"xls", ms + "excel", Spreadsheet, ""},
	SpreadsheetML2003: {"xml", "application/xml", Spreadsheet, ""},
	PPTX:              {"pptx", ooxml + "presentationml.presentation", Presentation, ooxml + "presentationml.presentation.main+xml"},
	PPTM:              {"pptm", ms + "powerpoint.presentation.macroEnabled.12", Presentation, ms + "powerpoint.presentation.macroEnabled.main+xml"},
	POTX:              {"potx", ooxml + "presentationml.template", Presentation, ooxml + "presentationml.template.main+xml"},
	POTM:              {"potm", ms + "powerpoint.template.macroEnabled.12", Presentation, ms + "powerpoint.template.macroEnabled.main+xml"},
	PPSX:              {"ppsx", ooxml + "presentationml.slideshow", Presentation, ooxml + "presentationml.slideshow.main+xml"},
	PPSM:              {"ppsm", ms + "powerpoint.slideshow.macroEnabled.12", Presentation, ms + "powerpoint.slideshow.macroEnabled.main+xml"},
	PPAM:              {"ppam", ms + "powerpoint.addin.macroEnabled.12", Presentation, ms + "powerpoint.addin.macroEnabled.main+xml"},
	PPT:               {"ppt", ms + "powerpoint", Presentation, ""},
	RTF:               {"rtf", "application/rtf", Document, ""},
	ODT:               {"odt", odf + "text", Document, ""},
	ODS:               {"ods", odf + "spreadsheet", Spreadsheet, ""},
	ODP:               {"odp", odf + "presentation", Presentation, ""},
	FODT:              {"fodt", odf + "text", Document, ""},
	FODS:              {"fods", odf + "spreadsheet", Spreadsheet, ""},
	FODP:              {"fodp", odf + "presentation", Presentation, ""},
	CSV:               {"csv", "text/csv", Spreadsheet, ""},
	TSV:               {"tsv", "text/tab-separated-values", Spreadsheet, ""},
	HTML:              {"html", "text/html", KindUnknown, ""},
	Markdown:          {"md", "text/markdown", KindUnknown, ""},
	OTT:               {"ott", odf + "text-template", Document, ""},
	OTS:               {"ots", odf + "spreadsheet-template", Spreadsheet, ""},
	OTP:               {"otp", odf + "presentation-template", Presentation, ""},
	PDF:               {"pdf", "application/pdf", KindUnknown, ""},
	PNG:               {"png", "image/png", KindUnknown, ""},
	JPEG:              {"jpeg", "image/jpeg", KindUnknown, ""},
	TIFF:              {"tiff", "image/tiff", KindUnknown, ""},
	WebP:              {"webp", "image/webp", KindUnknown, ""},
	SVG:               {"svg", "image/svg+xml", KindUnknown, ""},
	FlatDOCX:          {"xml", "application/xml", Document, ""},
	FlatXLSX:          {"xml", "application/xml", Spreadsheet, ""},
	FlatPPTX:          {"xml", "application/xml", Presentation, ""},
	XLSLegacy:         {"xls", ms + "excel", Spreadsheet, ""},
	Text:              {"txt", "text/plain", KindUnknown, ""},
}

func (f Format) valid() Format {
	if int(f) >= len(table) {
		return Unknown
	}
	return f
}

// String returns the usual file extension without its dot, such as "docx", or
// "unknown". The 2003 XML and Flat OPC formats all give "xml", and both XLS
// formats "xls".
func (f Format) String() string { return table[f.valid()].name }

// Extension returns the usual file extension with its dot, or "" for Unknown.
func (f Format) Extension() string {
	if f.valid() == Unknown {
		return ""
	}
	return "." + table[f.valid()].name
}

// MediaType returns the media type of files of the format, or "" for Unknown.
func (f Format) MediaType() string { return table[f.valid()].media }

// Kind returns the family of the format.
func (f Format) Kind() Kind { return table[f.valid()].kind }

// All iterates over every format but Unknown.
func All() iter.Seq[Format] {
	return func(yield func(Format) bool) {
		for f := Unknown + 1; int(f) < len(table); f++ {
			if !yield(f) {
				return
			}
		}
	}
}

// Extensions returns the file extensions of the format, lower case with their
// dot, the usual one first, or nil for Unknown.
func (f Format) Extensions() []string {
	switch f.valid() {
	case Unknown:
		return nil
	case JPEG:
		return []string{".jpeg", ".jpg"}
	case TIFF:
		return []string{".tiff", ".tif"}
	case HTML:
		return []string{".html", ".htm"}
	case Markdown:
		return []string{".md", ".markdown"}
	}
	return []string{f.Extension()}
}

// ByExtension returns the format the extension of a file name stands for,
// without regard to case; a bare extension with its dot, such as ".docx", does
// as well. It is Unknown for a name without one, for an extension no format
// has and for ".xml", which several share. ".xls" is XLS. A name says nothing
// about what a file holds: see [Detect] for that.
func ByExtension(name string) Format {
	base := name[strings.LastIndexAny(name, `/\`)+1:]
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 {
		return Unknown
	}
	ext := strings.ToLower(base[dot:])
	if ext == ".xml" {
		return Unknown
	}
	for f := range All() {
		if slices.Contains(f.Extensions(), ext) {
			return f
		}
	}
	return Unknown
}

// IsTemplate reports a format of templates, from which new files are made.
func (f Format) IsTemplate() bool {
	switch f {
	case DOTX, DOTM, XLTX, XLTM, POTX, POTM, OTT, OTS, OTP:
		return true
	}
	return false
}

// HasMacros reports a format whose files may hold macros and say so by it. The
// binary formats, which may hold them too, are not reported.
func (f Format) HasMacros() bool {
	switch f {
	case DOCM, DOTM, XLSM, XLTM, XLAM, PPTM, POTM, PPSM, PPAM:
		return true
	}
	return false
}

// IsFlat reports the XML form of a format that is otherwise a package: a whole
// document in one file.
func (f Format) IsFlat() bool {
	switch f {
	case FlatDOCX, FlatXLSX, FlatPPTX, FODT, FODS, FODP, WordML2003, SpreadsheetML2003:
		return true
	}
	return false
}

// Flat returns the Flat OPC form of a word-processing, spreadsheet or
// presentation package format, and Unknown for any other.
func (f Format) Flat() Format {
	switch f {
	case DOCX, DOCM, DOTX, DOTM, FlatDOCX:
		return FlatDOCX
	case XLSX, XLSM, XLTX, XLTM, XLAM, FlatXLSX:
		return FlatXLSX
	case PPTX, PPTM, POTX, POTM, PPSX, PPSM, PPAM, FlatPPTX:
		return FlatPPTX
	}
	return Unknown
}
