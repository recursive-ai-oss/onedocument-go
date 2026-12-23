package officeart

import (
	"slices"
	"strings"
)

// presets are the DrawingML shapes of the MSOSPT values ([MS-ODRAW] 2.4.24),
// by value. A dash is a shape that has no preset.
var presets = strings.Fields(`- rect roundRect ellipse diamond triangle rtTriangle parallelogram trapezoid hexagon
	octagon plus star5 rightArrow rightArrow homePlate cube wedgeRoundRectCallout star16 arc line plaque can donut
	- - - - - - - - straightConnector1 bentConnector2 bentConnector3 bentConnector4 bentConnector5 curvedConnector2
	curvedConnector3 curvedConnector4 curvedConnector5 callout1 callout2 callout3 accentCallout1 accentCallout2
	accentCallout3 borderCallout1 borderCallout2 borderCallout3 accentBorderCallout1 accentBorderCallout2
	accentBorderCallout3 ribbon ribbon2 chevron pentagon noSmoking star8 star16 star32 wedgeRectCallout
	wedgeRoundRectCallout wedgeEllipseCallout wave foldedCorner leftArrow downArrow upArrow leftRightArrow
	upDownArrow irregularSeal1 irregularSeal2 lightningBolt heart rect quadArrow leftArrowCallout rightArrowCallout
	upArrowCallout downArrowCallout leftRightArrowCallout upDownArrowCallout quadArrowCallout bevel leftBracket
	rightBracket leftBrace rightBrace leftUpArrow bentUpArrow bentArrow star24 stripedRightArrow notchedRightArrow
	blockArc smileyFace verticalScroll horizontalScroll circularArrow circularArrow uturnArrow curvedRightArrow
	curvedLeftArrow curvedUpArrow curvedDownArrow cloudCallout ellipseRibbon ellipseRibbon2 flowChartProcess
	flowChartDecision flowChartInputOutput flowChartPredefinedProcess flowChartInternalStorage flowChartDocument
	flowChartMultidocument flowChartTerminator flowChartPreparation flowChartManualInput flowChartManualOperation
	flowChartConnector flowChartPunchedCard flowChartPunchedTape flowChartSummingJunction flowChartOr
	flowChartCollate flowChartSort flowChartExtract flowChartMerge flowChartOfflineStorage flowChartOnlineStorage
	flowChartMagneticTape flowChartMagneticDisk flowChartMagneticDrum flowChartDisplay flowChartDelay
	- - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - - -
	flowChartAlternateProcess flowChartOffpageConnector callout1 accentCallout1 borderCallout1 accentBorderCallout1
	leftRightUpArrow sun moon bracketPair bracePair star4 doubleWave actionButtonBlank actionButtonHome
	actionButtonHelp actionButtonInformation actionButtonForwardNext actionButtonBackPrevious actionButtonEnd
	actionButtonBeginning actionButtonReturn actionButtonDocument actionButtonSound actionButtonMovie rect rect`)

// Preset returns the DrawingML preset of a shape type, or nothing.
func Preset(kind int) string {
	if kind > 0 && kind < len(presets) && presets[kind] != "-" {
		return presets[kind]
	}
	return ""
}

// ShapeType returns the first shape type that has the preset, 0 for none.
func ShapeType(preset string) int {
	return max(slices.Index(presets, preset), 0)
}
