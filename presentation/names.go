package presentation

import "strings"

// The namespaces used here, in their Transitional form.
const (
	nsP   = "http://schemas.openxmlformats.org/presentationml/2006/main"
	nsA   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsR   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsMC  = "http://schemas.openxmlformats.org/markup-compatibility/2006"
	nsM   = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	nsC   = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsDgm = "http://schemas.openxmlformats.org/drawingml/2006/diagram"
	nsP14 = "http://schemas.microsoft.com/office/powerpoint/2010/main"
	// [MS-PPTX] 2.1: the comments of PowerPoint 2019 and later.
	nsP188 = "http://schemas.microsoft.com/office/powerpoint/2018/8/main"
	nsPC   = "http://schemas.microsoft.com/office/powerpoint/2013/main/command"
)

const strictBase = "http://purl.oclc.org/ooxml/"

// Relationship types, Transitional spellings.
const (
	relBase           = nsR + "/"
	relOfficeDocument = relBase + "officeDocument"
	relSlide          = relBase + "slide"
	relLayout         = relBase + "slideLayout"
	relMaster         = relBase + "slideMaster"
	relTheme          = relBase + "theme"
	relNotes          = relBase + "notesSlide"
	relNotesMaster    = relBase + "notesMaster"
	relHandoutMaster  = relBase + "handoutMaster"
	relComments       = relBase + "comments"
	relAuthors        = relBase + "commentAuthors"
	relHyperlink      = relBase + "hyperlink"
	relImage          = relBase + "image"
	relVideo          = relBase + "video"
	relAudio          = relBase + "audio"
	relFont           = relBase + "font"
	relPresProps      = relBase + "presProps"
	relViewProps      = relBase + "viewProps"
	relTableStyles    = relBase + "tableStyles"
	relVBA            = "http://schemas.microsoft.com/office/2006/relationships/vbaProject"
	relMedia          = "http://schemas.microsoft.com/office/2007/relationships/media"
	relHDPhoto        = "http://schemas.microsoft.com/office/2007/relationships/hdphoto"
	relModernComments = "http://schemas.microsoft.com/office/2018/10/relationships/comments"
	relModernAuthors  = "http://schemas.microsoft.com/office/2018/10/relationships/authors"
)

// Content types.
const (
	ctBase          = "application/vnd.openxmlformats-officedocument."
	ctPML           = ctBase + "presentationml."
	ctSlide         = ctPML + "slide+xml"
	ctLayout        = ctPML + "slideLayout+xml"
	ctMaster        = ctPML + "slideMaster+xml"
	ctNotes         = ctPML + "notesSlide+xml"
	ctNotesMaster   = ctPML + "notesMaster+xml"
	ctPresProps     = ctPML + "presProps+xml"
	ctViewProps     = ctPML + "viewProps+xml"
	ctTableStyles   = ctPML + "tableStyles+xml"
	ctComments      = ctPML + "comments+xml"
	ctAuthors       = ctPML + "commentAuthors+xml"
	ctModern        = "application/vnd.ms-powerpoint.comments+xml"
	ctModernAuthors = "application/vnd.ms-powerpoint.authors+xml"
)

// relType returns the spelling of a relationship type for the conformance class
// of the package (ECMA-376 Part 1, 2.1).
func (p *Presentation) relType(t string) string {
	if p.pkg.Strict() {
		if rest, ok := strings.CutPrefix(t, relBase); ok {
			return strictBase + "officeDocument/relationships/" + rest
		}
	}
	return t
}

// namespace returns the spelling of a namespace for the conformance class of
// the package.
func (p *Presentation) namespace(ns string) string {
	if p.pkg.Strict() {
		switch ns {
		case nsP:
			return strictBase + "presentationml/main"
		case nsA:
			return strictBase + "drawingml/main"
		case nsR:
			return strictBase + "officeDocument/relationships"
		}
	}
	return ns
}
