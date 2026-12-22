package document

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// RunProperty names one property of [RunProperties], to take it away.
type RunProperty uint8

// The run properties.
const (
	RunStyle RunProperty = iota + 1
	RunFontASCII
	RunFontHighANSI
	RunFontEastAsia
	RunFontComplexScript
	RunFontHint
	RunBold
	RunBoldComplex
	RunItalic
	RunItalicComplex
	RunCaps
	RunSmallCaps
	RunStrike
	RunDoubleStrike
	RunOutline
	RunShadow
	RunEmboss
	RunImprint
	RunHidden
	RunWebHidden
	RunSpecHidden
	RunNoProof
	RunRightToLeft
	RunComplex
	RunSize
	RunSizeComplex
	RunColor
	RunUnderline
	RunHighlight
	RunShading
	RunBorder
	RunVerticalAlign
	RunPosition
	RunSpacing
	RunScale
	RunKern
	RunEmphasis
	RunLanguage
	RunLanguageEastAsia
	RunLanguageBidi
)

// Each path names an element below the property element, or attributes of one:
// steps are separated by slashes, and commas separate other spellings.
var runPaths = [...]string{
	RunStyle: "rStyle", RunFontASCII: "rFonts@ascii,asciiTheme", RunFontHighANSI: "rFonts@hAnsi,hAnsiTheme",
	RunFontEastAsia: "rFonts@eastAsia,eastAsiaTheme", RunFontComplexScript: "rFonts@cs,cstheme", RunFontHint: "rFonts@hint",
	RunBold: "b", RunBoldComplex: "bCs", RunItalic: "i", RunItalicComplex: "iCs", RunCaps: "caps", RunSmallCaps: "smallCaps",
	RunStrike: "strike", RunDoubleStrike: "dstrike", RunOutline: "outline", RunShadow: "shadow", RunEmboss: "emboss",
	RunImprint: "imprint", RunHidden: "vanish", RunWebHidden: "webHidden", RunSpecHidden: "specVanish", RunNoProof: "noProof",
	RunRightToLeft: "rtl", RunComplex: "cs", RunSize: "sz", RunSizeComplex: "szCs", RunColor: "color", RunUnderline: "u",
	RunHighlight: "highlight", RunShading: "shd", RunBorder: "bdr", RunVerticalAlign: "vertAlign", RunPosition: "position",
	RunSpacing: "spacing", RunScale: "w", RunKern: "kern", RunEmphasis: "em", RunLanguage: "lang@val",
	RunLanguageEastAsia: "lang@eastAsia", RunLanguageBidi: "lang@bidi",
}

// ParagraphProperty names one property of [ParagraphProperties], to take it
// away.
type ParagraphProperty uint8

// The paragraph properties.
const (
	ParagraphStyleReference ParagraphProperty = iota + 1
	ParagraphAlignment
	ParagraphIndentStart
	ParagraphIndentEnd
	ParagraphFirstLine
	ParagraphHanging
	ParagraphSpaceBefore
	ParagraphSpaceAfter
	ParagraphAutoBefore
	ParagraphAutoAfter
	ParagraphLineSpacing
	ParagraphKeepNext
	ParagraphKeepLines
	ParagraphPageBreakBefore
	ParagraphWidowControl
	ParagraphContextualSpacing
	ParagraphSuppressLineNumbers
	ParagraphSuppressHyphen
	ParagraphRightToLeft
	ParagraphMirrorIndents
	ParagraphSnapToGrid
	ParagraphWordWrap
	ParagraphOutlineLevel
	ParagraphList
	ParagraphListLevel
	ParagraphTabs
	ParagraphBorderTop
	ParagraphBorderLeft
	ParagraphBorderBottom
	ParagraphBorderRight
	ParagraphBorderBetween
	ParagraphBorderBar
	ParagraphShading
)

var paragraphPaths = [...]string{
	ParagraphStyleReference: "pStyle", ParagraphAlignment: "jc", ParagraphIndentStart: "ind@start,left,startChars,leftChars",
	ParagraphIndentEnd: "ind@end,right,endChars,rightChars", ParagraphFirstLine: "ind@firstLine,firstLineChars",
	ParagraphHanging: "ind@hanging,hangingChars", ParagraphSpaceBefore: "spacing@before,beforeLines",
	ParagraphSpaceAfter: "spacing@after,afterLines", ParagraphAutoBefore: "spacing@beforeAutospacing",
	ParagraphAutoAfter: "spacing@afterAutospacing", ParagraphLineSpacing: "spacing@line,lineRule", ParagraphKeepNext: "keepNext",
	ParagraphKeepLines: "keepLines", ParagraphPageBreakBefore: "pageBreakBefore", ParagraphWidowControl: "widowControl",
	ParagraphContextualSpacing: "contextualSpacing", ParagraphSuppressLineNumbers: "suppressLineNumbers",
	ParagraphSuppressHyphen: "suppressAutoHyphens", ParagraphRightToLeft: "bidi", ParagraphMirrorIndents: "mirrorIndents",
	ParagraphSnapToGrid: "snapToGrid", ParagraphWordWrap: "wordWrap", ParagraphOutlineLevel: "outlineLvl",
	ParagraphList: "numPr/numId", ParagraphListLevel: "numPr/ilvl", ParagraphTabs: "tabs", ParagraphBorderTop: "pBdr/top",
	ParagraphBorderLeft: "pBdr/left,start", ParagraphBorderBottom: "pBdr/bottom", ParagraphBorderRight: "pBdr/right,end",
	ParagraphBorderBetween: "pBdr/between", ParagraphBorderBar: "pBdr/bar", ParagraphShading: "shd",
}

// TableProperty names one property of [TableProperties], to take it away.
type TableProperty uint8

// The table properties.
const (
	TableStyleReference TableProperty = iota + 1
	TableWidth
	TableAlignment
	TableIndent
	TableCellSpacing
	TableFixedLayout
	TableRightToLeft
	TableLookFlags
	TableBorderSet
	TableCellMargins
	TableShading
)

var tablePaths = [...]string{
	TableStyleReference: "tblStyle", TableWidth: "tblW", TableAlignment: "jc", TableIndent: "tblInd",
	TableCellSpacing: "tblCellSpacing", TableFixedLayout: "tblLayout", TableRightToLeft: "bidiVisual", TableLookFlags: "tblLook",
	TableBorderSet: "tblBorders", TableCellMargins: "tblCellMar", TableShading: "shd",
}

// RowProperty names one property of [RowProperties], to take it away.
type RowProperty uint8

// The row properties.
const (
	RowHeight RowProperty = iota + 1
	RowExactHeight
	RowHeader
	RowCantSplit
)

var rowPaths = [...]string{RowHeight: "trHeight", RowExactHeight: "trHeight@hRule", RowHeader: "tblHeader", RowCantSplit: "cantSplit"}

// CellProperty names one property of [CellProperties], to take it away.
type CellProperty uint8

// The cell properties.
const (
	CellWidth CellProperty = iota + 1
	CellBorderSet
	CellShading
	CellMargins
	CellVerticalAlign
	CellTextDirection
	CellNoWrap
	CellFitText
)

var cellPaths = [...]string{
	CellWidth: "tcW", CellBorderSet: "tcBorders", CellShading: "shd", CellMargins: "tcMar", CellVerticalAlign: "vAlign",
	CellTextDirection: "textDirection", CellNoWrap: "noWrap", CellFitText: "tcFitText",
}

// pathsOf looks the properties up.
func pathsOf[P ~uint8](table []string, props []P) ([]string, error) {
	out := make([]string, len(props))
	for i, p := range props {
		if p == 0 || int(p) >= len(table) {
			return nil, invalid("docx.property", "no such property")
		}
		out[i] = table[p]
	}
	return out, nil
}

// takeAway removes what the paths name below n, and elements this leaves
// empty.
func takeAway(n markup.Node, paths []string) error {
	for _, path := range paths {
		elements, attributes, _ := strings.Cut(path, "@")
		step, rest, deeper := strings.Cut(elements, "/")
		var found []markup.Node
		for c := range n.Elements() {
			if slices.Contains(strings.Split(step, ","), wName(c)) {
				found = append(found, c)
			}
		}
		for _, c := range found {
			switch {
			case deeper:
				sub := rest
				if attributes != "" {
					sub += "@" + attributes
				}
				if err := takeAway(c, []string{sub}); err != nil {
					return err
				}
			case attributes != "":
				for _, a := range strings.Split(attributes, ",") {
					c.RemoveAttr(nsW, a)
					c.RemoveAttr("", a)
				}
			default:
				if err := c.Remove(); err != nil {
					return err
				}
				continue
			}
			if err := dropEmpty(c); err != nil {
				return err
			}
		}
	}
	return nil
}

// unset takes properties away from the element that get returns, if there is
// one, and removes the element when nothing is left in it.
func unset[P ~uint8](props markup.Node, table []string, names []P) error {
	paths, err := pathsOf(table, names)
	if err != nil || props.IsZero() {
		return err
	}
	if err := takeAway(props, paths); err != nil {
		return err
	}
	return dropEmpty(props)
}

// Unset removes direct properties of the run, so that they are inherited
// again. The other properties stay.
func (r Run) Unset(props ...RunProperty) error { return unset(r.rPr(), runPaths[:], props) }

// Unset removes direct properties of the paragraph; see [Run.Unset].
func (p Paragraph) Unset(props ...ParagraphProperty) error {
	return unset(p.pPr(), paragraphPaths[:], props)
}

// UnsetMark removes direct properties of the paragraph mark.
func (p Paragraph) UnsetMark(props ...RunProperty) error {
	pPr := p.pPr()
	if err := unset(pPr.Child(nsW, "rPr"), runPaths[:], props); err != nil || pPr.IsZero() {
		return err
	}
	return dropEmpty(pPr)
}

// Unset removes direct properties of the table.
func (t Table) Unset(props ...TableProperty) error {
	return unset(t.node.Child(nsW, "tblPr"), tablePaths[:], props)
}

// Unset removes properties of the row.
func (r Row) Unset(props ...RowProperty) error {
	return unset(r.node.Child(nsW, "trPr"), rowPaths[:], props)
}

// Unset removes direct properties of the cell.
func (c Cell) Unset(props ...CellProperty) error {
	return unset(c.node.Child(nsW, "tcPr"), cellPaths[:], props)
}

// UnsetRunProperties removes run properties the style states.
func (s Style) UnsetRunProperties(props ...RunProperty) error {
	return unset(s.node.Child(nsW, "rPr"), runPaths[:], props)
}

// UnsetParagraphProperties removes paragraph properties the style states.
func (s Style) UnsetParagraphProperties(props ...ParagraphProperty) error {
	return unset(s.node.Child(nsW, "pPr"), paragraphPaths[:], props)
}

// UnsetText is [Tracker.FormatText] for taking direct properties away from
// length characters from offset.
func (t *Tracker) UnsetText(p Paragraph, offset, length int, props ...RunProperty) error {
	if _, err := pathsOf(runPaths[:], props); err != nil {
		return err
	}
	list, err := cutOut(p, offset, length)
	if err != nil {
		return err
	}
	for _, u := range list {
		if u.math || (Run{p, u.node}).rPr().IsZero() {
			continue
		}
		r := Run{p, u.node}
		if t.own(u.node) {
			err = r.Unset(props...)
		} else {
			// The element must stay to hold the record of what it was.
			paths, _ := pathsOf(runPaths[:], props)
			err = t.record(r.rPr, "rPrChange", "rPr", func() error { return takeAway(r.rPr(), paths) }, "ins", "del", "moveFrom", "moveTo")
		}
		if err != nil {
			return err
		}
	}
	return nil
}
