package accessibility

import "recursiveai.org/go/onedocument/format"

// Rule identifies a check. The identifiers are stable.
type Rule string

// The rules. The comment of each says when it fires.
const (
	// AltTextMissing: a picture, chart, diagram, group, embedded object, media
	// or shape without text has no alternative text and is not marked
	// decorative.
	AltTextMissing Rule = "alt-text.missing"
	// AltTextFileName: the alternative text is a path or ends like a file name.
	AltTextFileName Rule = "alt-text.file-name"
	// AltTextSuggested: the alternative text was generated and not reviewed.
	AltTextSuggested Rule = "alt-text.suggested"
	// TableHeaderRow: a table has no header row.
	TableHeaderRow Rule = "table.header-row"
	// TableMergedCells: a table, or a worksheet, has merged cells.
	TableMergedCells Rule = "table.merged-cells"
	// TableIrregularGrid: the rows of a table differ in their number of columns.
	TableIrregularGrid Rule = "table.irregular-grid"
	// TableNested: a table is inside a cell of another.
	TableNested Rule = "table.nested"
	// TableBlankCells: a whole row or column of a table is empty.
	TableBlankCells Rule = "table.blank-cells"
	// TableDefaultName: a workbook table is named Table1, Table2 and so on.
	TableDefaultName Rule = "table.default-name"
	// ContrastLow: text is below the WCAG 2.1 contrast ratio of 4.5 to 1, or of
	// 3 to 1 for text of 18 points, or of 14 points and bold.
	ContrastLow Rule = "contrast.low"
	// DocumentTitle: the title property is empty.
	DocumentTitle Rule = "document.title"
	// DocumentLanguage: no language is set for the text.
	DocumentLanguage Rule = "document.language"
	// ContentControlTitle: a content control of a form has no title.
	ContentControlTitle Rule = "content-control.title"
	// HeadingsMissing: 500 words or more have no heading and no table of
	// contents.
	HeadingsMissing Rule = "headings.missing"
	// HeadingsSkipped: a heading is more than one level below the one before.
	HeadingsSkipped Rule = "headings.skipped"
	// SpacingCharacters: 3 or more spaces, or 2 or more tabs, lie between words.
	SpacingCharacters Rule = "spacing.blank-characters"
	// SpacingParagraphs: 2 or more empty paragraphs follow each other.
	SpacingParagraphs Rule = "spacing.blank-paragraphs"
	// FloatingObject: a picture or shape floats rather than sitting in the text.
	FloatingObject Rule = "floating.object"
	// HyperlinkText: the text of a link is empty, generic or the address.
	HyperlinkText Rule = "hyperlink.text"
	// WatermarkImage: a header holds a picture watermark.
	WatermarkImage Rule = "watermark.image"
	// SheetDefaultName: a sheet keeps its default name.
	SheetDefaultName Rule = "sheet.default-name"
	// SheetBlank: a worksheet holds nothing.
	SheetBlank Rule = "sheet.blank"
	// NumberFormatRedOnly: only the colour red tells that a number is negative.
	NumberFormatRedOnly Rule = "number-format.red-only"
	// SlideTitleMissing: a slide has no title.
	SlideTitleMissing Rule = "slide.title-missing"
	// SlideTitleDuplicate: a slide has the title of an earlier one.
	SlideTitleDuplicate Rule = "slide.title-duplicate"
	// SlideReadingOrder: the title of a slide is not read first.
	SlideReadingOrder Rule = "slide.reading-order"
	// SectionDefaultName: a section keeps a default name.
	SectionDefaultName Rule = "section.default-name"
	// SectionDuplicateName: two sections have the same name.
	SectionDuplicateName Rule = "section.duplicate-name"
	// MediaCaptions: audio or video has no caption track.
	MediaCaptions Rule = "media.captions"
)

// Severity is the category Office gives a finding.
type Severity uint8

// The severities, the gravest first.
const (
	// Error: the content is hard or impossible to use.
	Error Severity = iota + 1
	// Warning: the content is hard to use in most cases.
	Warning
	// Tip: the content can be understood but could be better.
	Tip
	// IntelligentServices: generated content waits for review.
	IntelligentServices
)

// String returns "error", "warning", "tip" or "intelligent-services".
func (s Severity) String() string {
	switch s {
	case Error:
		return "error"
	case Warning:
		return "warning"
	case Tip:
		return "tip"
	case IntelligentServices:
		return "intelligent-services"
	}
	return "unknown"
}

// RuleInfo describes a rule.
type RuleInfo struct {
	Rule     Rule
	Severity Severity
	// Name is a short title of the rule and Description a sentence on what it
	// asks for, both in English.
	Name, Description string
	// OfficeRule is the name of the rule in Microsoft's list of the
	// Accessibility Checker's rules that this one checks; "" for a check that
	// list does not name.
	OfficeRule string
	// Kinds are the kinds of file the rule applies to.
	Kinds []format.Kind
}

const (
	inWord = 1 << iota
	inSheet
	inSlides
)

var catalog = []struct {
	rule     Rule
	severity Severity
	kinds    uint8
}{
	{AltTextMissing, Error, inWord | inSheet | inSlides},
	{AltTextFileName, Error, inWord | inSheet | inSlides},
	{AltTextSuggested, IntelligentServices, inWord | inSlides},
	{TableHeaderRow, Error, inWord | inSheet | inSlides},
	{TableMergedCells, Warning, inWord | inSheet | inSlides},
	{TableIrregularGrid, Warning, inWord | inSlides},
	{TableNested, Warning, inWord},
	{TableBlankCells, Warning, inWord | inSlides},
	{TableDefaultName, Tip, inSheet},
	{ContrastLow, Warning, inWord | inSheet | inSlides},
	{DocumentTitle, Tip, inWord | inSheet | inSlides},
	{DocumentLanguage, Tip, inWord | inSlides},
	{ContentControlTitle, Error, inWord},
	{HeadingsMissing, Tip, inWord},
	{HeadingsSkipped, Tip, inWord},
	{SpacingCharacters, Tip, inWord},
	{SpacingParagraphs, Tip, inWord},
	{FloatingObject, Warning, inWord},
	{HyperlinkText, Warning, inWord | inSheet | inSlides},
	{WatermarkImage, Warning, inWord},
	{SheetDefaultName, Warning, inSheet},
	{SheetBlank, Warning, inSheet},
	{NumberFormatRedOnly, Error, inSheet},
	{SlideTitleMissing, Error, inSlides},
	{SlideTitleDuplicate, Tip, inSlides},
	{SlideReadingOrder, Warning, inSlides},
	{SectionDefaultName, Error, inSlides},
	{SectionDuplicateName, Tip, inSlides},
	{MediaCaptions, Warning, inSlides},
}

// Rules returns every rule, in a fixed order.
func Rules() []RuleInfo {
	out := make([]RuleInfo, len(catalog))
	for i, r := range catalog {
		d := described[r.rule]
		out[i] = RuleInfo{Rule: r.rule, Severity: r.severity, Name: d.name, Description: d.description, OfficeRule: d.office}
		for j, k := range []format.Kind{format.Document, format.Spreadsheet, format.Presentation} {
			if r.kinds&(1<<j) != 0 {
				out[i].Kinds = append(out[i].Kinds, k)
			}
		}
	}
	return out
}

func severityOf(r Rule) Severity {
	for _, c := range catalog {
		if c.rule == r {
			return c.severity
		}
	}
	return 0
}
