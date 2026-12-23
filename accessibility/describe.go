package accessibility

// The names Microsoft gives the rules in "Rules for the Accessibility
// Checker".
const (
	oAltText     = "All non-text content has alternative text (alt text)"
	oHeaderRow   = "Tables specify column header information"
	oSimple      = "Table has a simple structure"
	oContrast    = "Sufficient contrast between text and background"
	oSheetNames  = "Sheet tabs have meaningful names"
	oRedOnly     = "Cells in an Excel worksheet don't use red-only formatting for negative numbers"
	oSections    = "All sections have meaningful names"
	oSectionsUni = "The section names in a deck are unique"
	oTitles      = "All slides have titles"
	oTitlesUni   = "Slide titles in a deck are unique"
	oOrder       = "The reading order of the objects on a slide presentation is logical"
	oFields      = "All content control fields have titles"
	oHeadings    = "Documents use heading styles"
	oCaptions    = "Closed captions are included for inserted audio and video"
	oSuggested   = "Suggested alternative text"
)

// described gives each rule its name, what it asks for and the rule of
// Office's list it stands for.
var described = map[Rule]struct{ name, description, office string }{
	AltTextMissing:       {"Missing alternative text", "Pictures, charts, diagrams, groups, embedded objects, media and shapes without text need alternative text or a decorative mark.", oAltText},
	AltTextFileName:      {"File name as alternative text", "Alternative text should describe the object, not name a file.", oAltText},
	AltTextSuggested:     {"Unreviewed alternative text", "Generated alternative text should be reviewed.", oSuggested},
	TableHeaderRow:       {"Table without a header row", "Tables need a header row that names their columns.", oHeaderRow},
	TableMergedCells:     {"Merged cells", "Merged cells make a table or worksheet hard to move through.", oSimple},
	TableIrregularGrid:   {"Split cells", "The rows of a table should have the same number of columns.", oSimple},
	TableNested:          {"Nested table", "A table should not stand inside a cell of another.", oSimple},
	TableBlankCells:      {"Blank row or column", "Empty rows and columns in a table read as its end.", ""},
	TableDefaultName:     {"Default table name", "A workbook table should have a name that says what it holds.", ""},
	ContrastLow:          {"Low contrast", "Text needs a contrast of 4.5 to 1 with its background, or 3 to 1 when large.", oContrast},
	DocumentTitle:        {"Missing title", "The title property should name the file's subject.", ""},
	DocumentLanguage:     {"Missing language", "The language of the text should be set so that it is pronounced right.", ""},
	ContentControlTitle:  {"Form field without a title", "Each content control of a form needs a title.", oFields},
	HeadingsMissing:      {"No headings", "Long documents need headings or a table of contents to move by.", oHeadings},
	HeadingsSkipped:      {"Skipped heading level", "Heading levels should not be skipped.", ""},
	SpacingCharacters:    {"Repeated blank characters", "Runs of spaces or tabs should not be used to lay out text.", ""},
	SpacingParagraphs:    {"Repeated blank paragraphs", "Empty paragraphs should not be used to space text.", ""},
	FloatingObject:       {"Floating object", "Floating pictures and shapes can be read out of order or not at all.", ""},
	HyperlinkText:        {"Unclear link text", "The text of a link should say where it leads.", ""},
	WatermarkImage:       {"Image watermark", "A picture watermark is not announced to readers.", ""},
	SheetDefaultName:     {"Default sheet name", "A sheet should have a name that says what it holds.", oSheetNames},
	SheetBlank:           {"Blank sheet", "Empty worksheets should be removed.", oSheetNames},
	NumberFormatRedOnly:  {"Red-only negative numbers", "Negative numbers need a sign or parentheses, not only the colour red.", oRedOnly},
	SlideTitleMissing:    {"Slide without a title", "Each slide needs a title to be found by.", oTitles},
	SlideTitleDuplicate:  {"Duplicate slide title", "Slide titles should tell the slides apart.", oTitlesUni},
	SlideReadingOrder:    {"Title not read first", "The title of a slide should be the first thing read.", oOrder},
	SectionDefaultName:   {"Default section name", "A section should have a name that says what it holds.", oSections},
	SectionDuplicateName: {"Duplicate section name", "Section names should tell the sections apart.", oSectionsUni},
	MediaCaptions:        {"Missing captions", "Audio and video need closed captions.", oCaptions},
}
