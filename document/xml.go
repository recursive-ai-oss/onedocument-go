package document

import (
	"iter"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// Namespaces, in their Transitional form.
const (
	nsW        = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	nsW14      = "http://schemas.microsoft.com/office/word/2010/wordml"
	nsR        = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	nsM        = "http://schemas.openxmlformats.org/officeDocument/2006/math"
	nsA        = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsC        = "http://schemas.openxmlformats.org/drawingml/2006/chart"
	nsWP       = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	nsPic      = "http://schemas.openxmlformats.org/drawingml/2006/picture"
	nsV        = "urn:schemas-microsoft-com:vml"
	nsO        = "urn:schemas-microsoft-com:office:office"
	nsMC       = markup.CompatibilityNamespace
	relBase    = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	ctBase     = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	ctRelation = "application/vnd.openxmlformats-package.relationships+xml"
)

// consumer reads Markup Compatibility as current Word does.
var consumer = markup.Consumer{Understands: func(ns string) bool {
	return strings.HasPrefix(ns, "http://schemas.openxmlformats.org/") ||
		strings.HasPrefix(ns, "http://purl.oclc.org/ooxml/") ||
		strings.HasPrefix(ns, "http://schemas.microsoft.com/office/") ||
		strings.HasPrefix(ns, "urn:schemas-microsoft-com:")
}}

// kids iterates over the child elements of n as Word reads them:
// mc:AlternateContent is replaced by the branch that applies.
func kids(n markup.Node) iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) {
		plain := true
		for c := n.FirstElement(); !c.IsZero(); c = c.NextElement() {
			if p := c.Prefix(); p != n.Prefix() || c.LocalName() == "AlternateContent" {
				plain = false
				break
			}
		}
		if plain {
			for c := n.FirstElement(); !c.IsZero(); {
				next := c.NextElement()
				if !yield(c) {
					return
				}
				c = next
			}
			return
		}
		consumer.Children(n)(yield)
	}
}

// isW reports whether n is the WordprocessingML element local.
func isW(n markup.Node, local string) bool { return n.Is(nsW, local) }

// wName returns the local name of a WordprocessingML element, or "".
func wName(n markup.Node) string {
	if name := n.Name(); name.Space == nsW {
		return name.Local
	}
	return ""
}

// child returns the first WordprocessingML child element with the name, looking
// through mc:AlternateContent.
func child(n markup.Node, local string) markup.Node {
	// kids reads every child before it gives the first, so a parent of many of
	// them, asked once for each, would take the square of their number. One
	// without alternate content is asked directly instead.
	if wide(n) && n.Child(nsMC, "AlternateContent").IsZero() {
		return n.Child(nsW, local)
	}
	for c := range kids(n) {
		if isW(c, local) {
			return c
		}
	}
	return markup.Node{}
}

// wide reports whether n has so many children that work which reads them all
// is worth keeping.
func wide(n markup.Node) bool {
	seen := 0
	for c := n.FirstElement(); !c.IsZero() && seen <= 64; c = c.NextElement() {
		seen++
	}
	return seen > 64
}

// attr returns a WordprocessingML attribute, accepting the unqualified form.
func attr(n markup.Node, local string) (string, bool) {
	if v, ok := n.Attr(nsW, local); ok {
		return v, true
	}
	return n.Attr("", local)
}

func attrS(n markup.Node, local string) string {
	v, _ := attr(n, local)
	return v
}

// val returns w:val.
func val(n markup.Node) string { return attrS(n, "val") }

// childVal returns the w:val of a child element.
func childVal(n markup.Node, local string) (string, bool) {
	c := child(n, local)
	if c.IsZero() {
		return "", false
	}
	return attr(c, "val")
}

func intAttr(n markup.Node, local string) (int, bool) {
	s, ok := attr(n, local)
	if !ok {
		return 0, false
	}
	return parseInt(s)
}

func parseInt(s string) (int, bool) {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 32)
	return int(v), err == nil
}

func childInt(n markup.Node, local string) (int, bool) {
	c := child(n, local)
	if c.IsZero() {
		return 0, false
	}
	return intAttr(c, "val")
}

// twipsAttr reads an attribute measured in twips.
func twipsAttr(n markup.Node, local string) Opt[Twips] {
	if s, ok := attr(n, local); ok {
		if v, ok := measure(s, 20); ok {
			return Set(Twips(v))
		}
	}
	return Opt[Twips]{}
}

// toggle reads an on/off property element.
func toggle(n markup.Node) bool {
	v, ok := attr(n, "val")
	return !ok || onOff(v)
}

// onChild reports whether the on/off property local is present and on.
func onChild(n markup.Node, local string) bool {
	c := child(n, local)
	return !c.IsZero() && toggle(c)
}

// tag writes XML fragments with the prefix a part uses for WordprocessingML.
type tag struct{ p string }

// writer returns the tag writer for the document holding n, declaring a prefix
// on the root element if the part uses WordprocessingML as its default
// namespace.
func writer(n markup.Node) tag {
	root := n.Document().Root()
	if p := root.Prefix(); p != "" && root.Name().Space == nsW {
		return tag{p}
	}
	for a := range root.Attrs() {
		if a.Name.Space == markup.XMLNSNamespace && a.Name.Local != "xmlns" && markup.Canonical(a.Value) == nsW {
			return tag{a.Name.Local}
		}
	}
	// ignored: the only failure is a "w" already bound elsewhere, and the
	// edit that follows then reports it.
	_ = root.SetAttr(markup.XMLNSNamespace, "w", nsW)
	return tag{"w"}
}

// el builds an element. Attributes are given as name, value pairs; names
// without a colon are put in the WordprocessingML namespace. inner is XML.
func (t tag) el(name, inner string, attrs ...string) string {
	var b strings.Builder
	b.WriteByte('<')
	b.WriteString(t.p + ":" + name)
	for i := 0; i+1 < len(attrs); i += 2 {
		b.WriteByte(' ')
		if !strings.Contains(attrs[i], ":") {
			b.WriteString(t.p + ":")
		}
		b.WriteString(attrs[i])
		b.WriteString(`="`)
		b.WriteString(markup.Escape(attrs[i+1]))
		b.WriteByte('"')
	}
	if inner == "" {
		b.WriteString("/>")
		return b.String()
	}
	b.WriteByte('>')
	b.WriteString(inner)
	b.WriteString("</" + t.p + ":" + name + ">")
	return b.String()
}

// runContent builds the content of a run for text: tabs, line feeds and form
// feeds become w:tab, w:br and page breaks.
func (t tag) runContent(text string, textName string) string {
	var b strings.Builder
	start := 0
	flush := func(end int) {
		if end <= start {
			return
		}
		s := text[start:end]
		b.WriteString("<" + t.p + ":" + textName)
		if s[0] == ' ' || s[len(s)-1] == ' ' || strings.Contains(s, "  ") {
			b.WriteString(` xml:space="preserve"`)
		}
		b.WriteString(">" + markup.Escape(s) + "</" + t.p + ":" + textName + ">")
	}
	for i := 0; i < len(text); i++ {
		var special string
		switch text[i] {
		case '\t':
			special = t.el("tab", "")
		case '\n':
			special = t.el("br", "")
		case '\f':
			special = t.el("br", "", "type", "page")
		case '\r':
			if i+1 < len(text) && text[i+1] == '\n' {
				flush(i)
				start = i + 1
				continue
			}
			special = t.el("cr", "")
		default:
			continue
		}
		flush(i)
		b.WriteString(special)
		start = i + 1
	}
	flush(len(text))
	return b.String()
}

// The order of the property elements in their containers (ECMA-376 Part 1,
// annex A). Editing inserts a new element at its place.
var (
	pPrOrder = order("pStyle keepNext keepLines pageBreakBefore framePr widowControl numPr suppressLineNumbers pBdr shd tabs suppressAutoHyphens kinsoku wordWrap overflowPunct topLinePunct autoSpaceDE autoSpaceDN bidi adjustRightInd snapToGrid spacing ind contextualSpacing mirrorIndents suppressOverlap jc textDirection textAlignment textboxTightWrap outlineLvl divId cnfStyle rPr sectPr pPrChange")
	rPrOrder = order("ins del moveFrom moveTo rStyle rFonts b bCs i iCs caps smallCaps strike dstrike outline shadow emboss imprint noProof snapToGrid vanish webHidden color spacing w kern position sz szCs highlight u effect bdr shd fitText vertAlign rtl cs em lang eastAsianLayout specVanish oMath rPrChange")

	tblPrOrder    = order("tblStyle tblpPr tblOverlap bidiVisual tblStyleRowBandSize tblStyleColBandSize tblW jc tblCellSpacing tblInd tblBorders shd tblLayout tblCellMar tblLook tblCaption tblDescription tblPrChange")
	trPrOrder     = order("cnfStyle divId gridBefore gridAfter wBefore wAfter cantSplit trHeight tblHeader tblCellSpacing jc hidden ins del trPrChange")
	tcPrOrder     = order("cnfStyle tcW gridSpan hMerge vMerge tcBorders shd noWrap tcMar textDirection tcFitText vAlign hideMark headers cellIns cellDel cellMerge tcPrChange")
	sectPrOrder   = order("headerReference footerReference footnotePr endnotePr type pgSz pgMar paperSrc pgBorders lnNumType pgNumType cols formProt vAlign noEndnote titlePg textDirection bidi rtlGutter docGrid printerSettings sectPrChange")
	stylesOrder   = order("name aliases basedOn next link autoRedefine hidden uiPriority semiHidden unhideWhenUsed qFormat locked personal personalCompose personalReply rsid pPr rPr tblPr trPr tcPr tblStylePr")
	settingsOrder = order("writeProtection view zoom removePersonalInformation removeDateAndTime doNotDisplayPageBoundaries displayBackgroundShape printPostScriptOverText printFractionalCharacterWidth printFormsData embedTrueTypeFonts embedSystemFonts saveSubsetFonts saveFormsData mirrorMargins alignBordersAndEdges bordersDoNotSurroundHeader bordersDoNotSurroundFooter gutterAtTop hideSpellingErrors hideGrammaticalErrors activeWritingStyle proofState formsDesign attachedTemplate linkStyles stylePaneFormatFilter stylePaneSortMethod documentType mailMerge revisionView trackRevisions doNotTrackMoves doNotTrackFormatting documentProtection autoFormatOverride styleLockTheme styleLockQFSet defaultTabStop autoHyphenation consecutiveHyphenLimit hyphenationZone doNotHyphenateCaps showEnvelope summaryLength clickAndTypeStyle defaultTableStyle evenAndOddHeaders bookFoldRevPrinting bookFoldPrinting bookFoldPrintingSheets drawingGridHorizontalSpacing drawingGridVerticalSpacing displayHorizontalDrawingGridEvery displayVerticalDrawingGridEvery doNotUseMarginsForDrawingGridOrigin drawingGridHorizontalOrigin drawingGridVerticalOrigin doNotShadeFormData noPunctuationKerning characterSpacingControl printTwoOnOne strictFirstAndLastChars noLineBreaksAfter noLineBreaksBefore savePreviewPicture doNotValidateAgainstSchema saveInvalidXml ignoreMixedContent alwaysShowPlaceholderText doNotDemarcateInvalidXml saveXmlDataOnly useXSLTWhenSaving saveThroughXslt showXMLTags alwaysMergeEmptyNamespace updateFields hdrShapeDefaults footnotePr endnotePr compat docVars rsids mathPr attachedSchema themeFontLang clrSchemeMapping doNotIncludeSubdocsInStats doNotAutoCompressPictures forceUpgrade captions readModeInkLockDown smartTagType schemaLibrary shapeDefaults doNotEmbedSmartTags decimalSymbol listSeparator")
)

func order(s string) map[string]int {
	m := map[string]int{}
	for i, n := range strings.Fields(s) {
		m[n] = i
	}
	return m
}

// rank places an element of a property container. Extension elements come after
// the standard ones and before the change record.
func rank(o map[string]int, n markup.Node) int {
	name := wName(n)
	// The settings hold two elements of other namespaces in their sequence.
	if l := n.LocalName(); l == "mathPr" || l == "schemaLibrary" {
		name = l
	}
	if name != "" {
		if i, ok := o[name]; ok {
			return i * 2
		}
	}
	change := -1
	for name, i := range o {
		if strings.HasSuffix(name, "Change") {
			change = i
		}
	}
	if change >= 0 {
		return change*2 - 1
	}
	return len(o) * 2
}

// insertOrdered puts the fragment, the element named local, at its place among
// the children of parent.
func insertOrdered(parent markup.Node, o map[string]int, local, fragment string) (markup.Node, error) {
	want := o[local] * 2
	for c := parent.FirstElement(); !c.IsZero(); c = c.NextElement() {
		if rank(o, c) > want {
			return c.InsertXMLBefore(fragment)
		}
	}
	return parent.AppendXML(fragment)
}

// removeAll removes every WordprocessingML child of parent with the name.
func removeAll(parent markup.Node, local string) error {
	for c := range parent.Elements() {
		if isW(c, local) {
			if err := c.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

// replaceChild sets the child element local to fragment, in place if one is
// there. An empty fragment removes it.
func replaceChild(parent markup.Node, o map[string]int, local, fragment string) error {
	old := parent.Child(nsW, local)
	switch {
	case fragment == "":
		return removeAll(parent, local)
	case old.IsZero():
		_, err := insertOrdered(parent, o, local, fragment)
		return err
	}
	_, err := old.ReplaceXML(fragment)
	return err
}

// ensure returns the child element local of parent, creating an empty one.
func ensure(parent markup.Node, o map[string]int, local string) (markup.Node, error) {
	if c := parent.Child(nsW, local); !c.IsZero() {
		return c, nil
	}
	t := writer(parent)
	return insertOrdered(parent, o, local, t.el(local, ""))
}

// ensureFirst returns the property child local of parent, creating it as the
// first child.
func ensureFirst(parent markup.Node, local string) (markup.Node, error) {
	if c := parent.Child(nsW, local); !c.IsZero() {
		return c, nil
	}
	t := writer(parent)
	return parent.PrependXML(t.el(local, ""))
}

// setW sets a WordprocessingML attribute.
func setW(n markup.Node, local, value string) error {
	writer(n) // makes sure a prefix is in scope
	return n.SetAttr(nsW, local, value)
}
