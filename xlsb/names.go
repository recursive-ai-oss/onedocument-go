package xlsb

import "slices"

// The names SpreadsheetML gives to the numbers of the binary records, each
// list in the order of the numbers.
var (
	borderStyles = []string{"none", "thin", "medium", "dashed", "dotted", "thick", "double", "hair", "mediumDashed",
		"dashDot", "mediumDashDot", "dashDotDot", "mediumDashDotDot", "slantDashDot"}
	fillPatterns = []string{"none", "solid", "mediumGray", "darkGray", "lightGray", "darkHorizontal", "darkVertical",
		"darkDown", "darkUp", "darkGrid", "darkTrellis", "lightHorizontal", "lightVertical", "lightDown", "lightUp",
		"lightGrid", "lightTrellis", "gray125", "gray0625"}
	horizontals = []string{"general", "left", "center", "right", "fill", "justify", "centerContinuous", "distributed"}
	verticals   = []string{"top", "center", "bottom", "justify", "distributed"}
	underlines  = map[int]string{1: "single", 2: "double", 0x21: "singleAccounting", 0x22: "doubleAccounting"}
	scripts     = []string{"", "superscript", "subscript"}
	schemes     = []string{"", "major", "minor"}
	paneNames   = []string{"bottomRight", "topRight", "bottomLeft", "topLeft"}
	sheetStates = []string{"visible", "hidden", "veryHidden"}
	// The permissions of BrtSheetProtection after the sheet flag, with whether
	// SpreadsheetML forbids the action when the attribute is absent.
	sheetActions = []struct {
		name      string
		forbidden bool
	}{{"objects", false}, {"scenarios", false}, {"formatCells", true}, {"formatColumns", true}, {"formatRows", true},
		{"insertColumns", true}, {"insertRows", true}, {"insertHyperlinks", true}, {"deleteColumns", true},
		{"deleteRows", true}, {"selectLockedCells", false}, {"sort", true}, {"autoFilter", true}, {"pivotTables", true},
		{"selectUnlockedCells", false}}
	cfTimePeriods = []struct {
		name                string
		template, parameter int
	}{{"today", 0x0F, 0}, {"tomorrow", 0x10, 6}, {"yesterday", 0x11, 1}, {"last7Days", 0x12, 2}, {"lastMonth", 0x13, 5},
		{"nextMonth", 0x14, 8}, {"thisWeek", 0x15, 3}, {"nextWeek", 0x16, 7}, {"lastWeek", 0x17, 4}, {"thisMonth", 0x18, 9}}
	cfvoTypes      = []string{"", "num", "min", "max", "percent", "percentile", "", "formula"}
	iconSets       = []string{"3Arrows", "3ArrowsGray", "3Flags", "3TrafficLights1", "3TrafficLights2", "3Signs", "3Symbols", "3Symbols2", "4Arrows", "4ArrowsGray", "4RedToBlack", "4Rating", "4TrafficLights", "5Arrows", "5ArrowsGray", "5Rating", "5Quarters"}
	cfOperators    = []string{"", "between", "notBetween", "equal", "notEqual", "greaterThan", "lessThan", "greaterThanOrEqual", "lessThanOrEqual"}
	textRules      = []string{"containsText", "notContainsText", "beginsWith", "endsWith"}
	textOperators  = []string{"containsText", "notContains", "beginsWith", "endsWith"}
	dvTypes        = []string{"none", "whole", "decimal", "list", "date", "time", "textLength", "custom"}
	dvOperators    = []string{"between", "notBetween", "equal", "notEqual", "greaterThan", "lessThan", "greaterThanOrEqual", "lessThanOrEqual"}
	errorStyles    = []string{"stop", "warning", "information"}
	filterOps      = []string{"", "lessThan", "equal", "lessThanOrEqual", "greaterThan", "notEqual", "greaterThanOrEqual"}
	totalsRowFuncs = []string{"none", "average", "count", "countNums", "max", "min", "sum", "stdDev", "var", "custom"}
	phoneticTypes  = []string{"halfwidthKatakana", "fullwidthKatakana", "Hiragana", "noConversion"}
	phoneticAlign  = []string{"noControl", "left", "center", "distributed"}
)

// nameAt returns the name of number i, "" when there is none.
func nameAt(list []string, i int) string {
	if i < 0 || i >= len(list) {
		return ""
	}
	return list[i]
}

// numberOf returns the number of a name, def when the list does not have it.
func numberOf(list []string, name string, def int) int {
	if i := slices.Index(list, name); i >= 0 && name != "" {
		return i
	}
	return def
}
