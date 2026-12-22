// Package format names the file formats this module deals with and tells which
// one a file is from its content, never from its name.
package format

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
)

// Kind is the family of documents a format holds.
type Kind uint8

// The kinds. KindUnknown is the kind of Unknown and of formats such as HTML
// that more than one family reads.
const (
	KindUnknown Kind = iota
	Word
	Spreadsheet
	Presentation
)

// String returns "word", "spreadsheet", "presentation" or "unknown".
func (k Kind) String() string {
	switch k {
	case Word:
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
	DOCX:              {"docx", ooxml + "wordprocessingml.document", Word, ooxml + "wordprocessingml.document.main+xml"},
	DOCM:              {"docm", ms + "word.document.macroEnabled.12", Word, ms + "word.document.macroEnabled.main+xml"},
	DOTX:              {"dotx", ooxml + "wordprocessingml.template", Word, ooxml + "wordprocessingml.template.main+xml"},
	DOTM:              {"dotm", ms + "word.template.macroEnabled.12", Word, ms + "word.template.macroEnabledTemplate.main+xml"},
	DOC:               {"doc", "application/msword", Word, ""},
	WordML2003:        {"xml", "application/xml", Word, ""},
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
	RTF:               {"rtf", "application/rtf", Word, ""},
	ODT:               {"odt", odf + "text", Word, ""},
	ODS:               {"ods", odf + "spreadsheet", Spreadsheet, ""},
	ODP:               {"odp", odf + "presentation", Presentation, ""},
	FODT:              {"fodt", odf + "text", Word, ""},
	FODS:              {"fods", odf + "spreadsheet", Spreadsheet, ""},
	FODP:              {"fodp", odf + "presentation", Presentation, ""},
	CSV:               {"csv", "text/csv", Spreadsheet, ""},
	TSV:               {"tsv", "text/tab-separated-values", Spreadsheet, ""},
	HTML:              {"html", "text/html", KindUnknown, ""},
	Markdown:          {"md", "text/markdown", KindUnknown, ""},
	OTT:               {"ott", odf + "text-template", Word, ""},
	OTS:               {"ots", odf + "spreadsheet-template", Spreadsheet, ""},
	OTP:               {"otp", odf + "presentation-template", Presentation, ""},
	PDF:               {"pdf", "application/pdf", KindUnknown, ""},
	PNG:               {"png", "image/png", KindUnknown, ""},
	JPEG:              {"jpeg", "image/jpeg", KindUnknown, ""},
	TIFF:              {"tiff", "image/tiff", KindUnknown, ""},
	WebP:              {"webp", "image/webp", KindUnknown, ""},
	SVG:               {"svg", "image/svg+xml", KindUnknown, ""},
}

func (f Format) valid() Format {
	if int(f) >= len(table) {
		return Unknown
	}
	return f
}

// String returns the usual file extension without its dot, such as "docx", or
// "unknown". The 2003 XML formats both give "xml".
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
