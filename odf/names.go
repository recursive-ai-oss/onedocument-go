package odf

import "strings"

// The XML namespaces of OpenDocument (Part 3, 1.4).
const (
	NSOffice       = urn + "office:1.0"
	NSText         = urn + "text:1.0"
	NSTable        = urn + "table:1.0"
	NSStyle        = urn + "style:1.0"
	NSDraw         = urn + "drawing:1.0"
	NSMeta         = urn + "meta:1.0"
	NSNumber       = urn + "datastyle:1.0"
	NSPresentation = urn + "presentation:1.0"
	NSChart        = urn + "chart:1.0"
	NSManifest     = urn + "manifest:1.0"
	NSFO           = urn + "xsl-fo-compatible:1.0"
	NSSVG          = urn + "svg-compatible:1.0"
	NSDC           = "http://purl.org/dc/elements/1.1/"
	NSXLink        = "http://www.w3.org/1999/xlink"
	NSXML          = "http://www.w3.org/XML/1998/namespace"

	urn = "urn:oasis:names:tc:opendocument:xmlns:"
)

// The media types of the kinds of document that this module reads.
const (
	MediaText                 = mediaBase + "text"
	MediaTextTemplate         = mediaBase + "text-template"
	MediaSpreadsheet          = mediaBase + "spreadsheet"
	MediaSpreadsheetTemplate  = mediaBase + "spreadsheet-template"
	MediaPresentation         = mediaBase + "presentation"
	MediaPresentationTemplate = mediaBase + "presentation-template"

	mediaBase = "application/vnd.oasis.opendocument."
)

// The names of the XML parts of a package (Part 2, 3.1).
const (
	ContentPart  = "content.xml"
	StylesPart   = "styles.xml"
	MetaPart     = "meta.xml"
	SettingsPart = "settings.xml"

	manifestPart = "META-INF/manifest.xml"
	mimetypePart = "mimetype"
	wrappedPart  = "encrypted-package"
)

var prefixes = []struct{ prefix, space string }{
	{"office", NSOffice}, {"text", NSText}, {"table", NSTable}, {"style", NSStyle}, {"draw", NSDraw},
	{"fo", NSFO}, {"svg", NSSVG}, {"meta", NSMeta}, {"dc", NSDC}, {"xlink", NSXLink},
	{"number", NSNumber}, {"presentation", NSPresentation},
}

// Declarations returns the namespace declarations, each preceded by a space,
// for the prefixes office, text, table, style, draw, fo, svg, meta, dc, xlink,
// number and presentation: what the root of a part written by hand declares.
func Declarations() string {
	var b strings.Builder
	for _, p := range prefixes {
		b.WriteString(" xmlns:" + p.prefix + `="` + p.space + `"`)
	}
	return b.String()
}

// bodyElement is the child of office:body for a media type (Part 3, 3.3).
func bodyElement(mediaType string) string {
	kind := strings.TrimSuffix(strings.TrimPrefix(mediaType, mediaBase), "-template")
	switch kind {
	case "spreadsheet", "presentation", "chart", "image":
		return kind
	case "graphics":
		return "drawing"
	}
	return "text"
}
