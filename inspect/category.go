package inspect

import "slices"

// Category is a kind of hidden or personal content.
type Category string

// The categories.
const (
	Comments            Category = "comments"             // comments, notes on cells and their authors
	Revisions           Category = "revisions"            // tracked changes and change histories
	Properties          Category = "properties"           // document properties, variables and comments on names
	PersonalInformation Category = "personal-information" // people, user names, printer settings, editing-session ids
	CustomXML           Category = "custom-xml"           // custom XML data, data bindings and tags
	HeadersFooters      Category = "headers-footers"      // headers, footers and watermarks
	HiddenText          Category = "hidden-text"          // text formatted as hidden, and strings no cell shows
	InvisibleContent    Category = "invisible-content"    // shapes and pictures marked hidden
	OffSlideContent     Category = "off-slide-content"    // shapes wholly outside their slide
	HiddenRowsColumns   Category = "hidden-rows-columns"  // hidden rows and columns of a sheet
	HiddenSheets        Category = "hidden-sheets"        // hidden and very hidden sheets
	HiddenNames         Category = "hidden-names"         // hidden defined names
	HiddenSlides        Category = "hidden-slides"        // slides left out of the show
	SpeakerNotes        Category = "speaker-notes"        // notes pages
	Ink                 Category = "ink"                  // ink drawings
	EmbeddedObjects     Category = "embedded-objects"     // embedded files and imported chunks
	Macros              Category = "macros"               // VBA projects and macro sheets
	ActiveX             Category = "active-x"             // ActiveX controls
	ExternalLinks       Category = "external-links"       // links to other workbooks and mail-merge sources
	RemoteTemplates     Category = "remote-templates"     // a template attached from elsewhere
	LinkedContent       Category = "linked-content"       // pictures and objects linked rather than stored
	DataConnections     Category = "data-connections"     // connections to databases and queries
	CollapsedHeadings   Category = "collapsed-headings"   // headings saved folded
	WebExtensions       Category = "web-extensions"       // add-ins and their saved state
	PivotCaches         Category = "pivot-caches"         // the data a PivotTable keeps a copy of
	DataModel           Category = "data-model"           // the embedded data model
	Thumbnails          Category = "thumbnails"           // the preview picture
)

var categories = []Category{
	Comments, Revisions, Properties, PersonalInformation, CustomXML, HeadersFooters, HiddenText, InvisibleContent,
	OffSlideContent, HiddenRowsColumns, HiddenSheets, HiddenNames, HiddenSlides, SpeakerNotes, Ink, EmbeddedObjects,
	Macros, ActiveX, ExternalLinks, RemoteTemplates, LinkedContent, DataConnections, CollapsedHeadings, WebExtensions,
	PivotCaches, DataModel, Thumbnails,
}

// Categories returns every category.
func Categories() []Category { return slices.Clone(categories) }

// ParseCategory returns the category of that name.
func ParseCategory(name string) (Category, bool) {
	c := Category(name)
	return c, slices.Contains(categories, c)
}

// ReportOnly reports whether content of the category is found but never
// removed.
func (c Category) ReportOnly() bool {
	switch c {
	case EmbeddedObjects, ActiveX, LinkedContent, PivotCaches, DataModel:
		return true
	}
	return false
}

// Default reports whether [Sanitize] removes the category when no option says
// otherwise. Hidden names, hidden slides, macros and external links are part
// of how a document works, so they are removed only when asked for.
func (c Category) Default() bool {
	switch c {
	case HiddenNames, HiddenSlides, Macros, ExternalLinks:
		return false
	}
	return slices.Contains(categories, c) && !c.ReportOnly()
}
