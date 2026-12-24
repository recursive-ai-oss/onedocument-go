// Package funcclass holds how the parameters of the worksheet functions take
// their arguments, where that differs from the default. The binary formats
// record it in the class of every operand token ([MS-XLS] 2.5.198.25,
// [MS-XLSB] 2.5.98.36), and it says where a formula of the time before dynamic
// arrays works on whole ranges.
//
// The kinds were read back from the tokens of files saved by desktop Excel 16.0.
package funcclass

import "strings"

// The kinds of parameter. Each gives the class of a reference and the class of
// anything else (a function's result, an array constant), and what an array
// formula changes.
const (
	// Value wants one value: value and value, whatever the formula.
	Value = 'v'
	// Ref takes references: reference and value. In an array formula the
	// expressions are arrays.
	Ref = 'r'
	// ScalarRef is Ref that an array formula does not change.
	ScalarRef = 's'
	// Array wants arrays: everything is an array.
	Array = 'a'
	// RefArray keeps references, and works expressions out as arrays.
	RefArray = 'x'
	// Follow is Value in a cell formula and Array in an array formula, as the
	// condition of IF. An array around it in a cell formula does not reach it:
	// SUMPRODUCT(IF(...)) has to be entered as an array.
	Follow = 'f'
)

// Params lists the kinds of the parameters of a function; the last repeat
// kinds repeat for further arguments. The zero value lists none.
type Params struct {
	kinds  string
	repeat int
}

// Kind is the kind of parameter i, or 0 when none is listed.
func (p Params) Kind(i int) byte {
	n := len(p.kinds)
	switch {
	case n == 0:
		return 0
	case i < n:
		return p.kinds[i]
	}
	r := min(p.repeat, n)
	return p.kinds[n-r+(i-n)%r]
}

// Of returns the parameters listed for the function of that name, in upper case.
func Of(name string) Params { return table[name] }

var table = map[string]Params{}

// What a formula of the time before dynamic arrays does with the range or
// expression written as a parameter, under implicit intersection.
const (
	// Inherit takes whole ranges where the call itself stands among arrays and
	// one cell elsewhere.
	Inherit = 0
	// Whole takes ranges and arrays whole wherever the call stands.
	Whole = 'a'
	// Single takes one cell even inside SUMPRODUCT, of a range written there
	// and of an expression.
	Single = 'f'
	// Reset is Single for an expression, and leaves a range written there
	// whole.
	Reset = 'r'
	// Expression is Single for an expression, and leaves a range written
	// there as Inherit does.
	Expression = 'e'
	// Cell is Inherit for a parameter the function could read a range from: a
	// range written there is intersected outside arrays.
	Cell = 'v'
	// Intersected is a range that is intersected even among arrays, while an
	// expression there is as Inherit.
	Intersected = 'k'
	// NoRange refuses a range of several cells with #VALUE!, as the functions
	// that were once an add-in do.
	NoRange = 'n'
)

// Kind returns what parameter i does: one of the constants Inherit to NoRange.
func (p Intersections) Kind(i int) byte {
	if k := p.own.Kind(i); k != 0 && k != '.' {
		return k
	}
	switch p.tokens.Kind(i) {
	case Array, RefArray:
		return Whole
	case Follow:
		return Single
	}
	return Inherit
}

// Intersections is what the parameters of a function do under implicit
// intersection. The zero value inherits everywhere.
type Intersections struct{ tokens, own Params }

// UnderIntersection returns those of the function of that name, in upper case.
func UnderIntersection(name string) Intersections {
	return Intersections{table[name], measured[name]}
}

// measured lists where desktop Excel 16.0 does with a parameter something
// else than its token class alone says. A '.' leaves the class to say.
var measured = map[string]Params{}

func init() {
	add := func(kinds string, repeat int, names string) {
		for _, name := range strings.Fields(names) {
			measured[name] = Params{kinds, repeat}
		}
	}
	// Every argument of a choice is worked out for one value; a range chosen
	// stays a range.
	add("f", 1, "IF IFS IFERROR IFNA CHOOSE SWITCH")
	add("n", 1, `BESSELI BESSELJ BESSELK BESSELY BIN2DEC BIN2HEX BIN2OCT COMPLEX CONVERT DEC2BIN DEC2HEX DEC2OCT
		DELTA ERF ERF.PRECISE ERFC ERFC.PRECISE FACTDOUBLE GESTEP HEX2BIN HEX2DEC HEX2OCT IMABS IMAGINARY
		IMARGUMENT IMCONJUGATE IMCOS IMDIV IMEXP IMLN IMPOWER IMREAL IMSIN IMSQRT IMSUB ISEVEN ISODD MROUND
		OCT2BIN OCT2DEC OCT2HEX QUOTIENT SQRTPI`)
	add("nnn.", 1, "SERIESSUM")
	add(".nr", 1, "DAVERAGE DCOUNT DCOUNTA DGET DMAX DMIN DPRODUCT DSTDEV DSTDEVP DSUM DVAR DVARP")
	add("rrer", 1, "HLOOKUP VLOOKUP")
	add(".r", 1, "INDEX")
	add("ff", 1, "HYPERLINK INDIRECT")
	add(".vfvv", 1, "OFFSET")
	add("r", 1, "MUNIT SEQUENCE")
	add("..vv", 1, "TTEST T.TEST")
	add("..vv", 1, "LINEST LOGEST")
	add("...v", 1, "GROWTH TREND")
	add("..r.", 1, "XIRR")
	add(".f.", 1, "ZTEST Z.TEST")
	add("r...rr", 1, "XLOOKUP")
	add("..f", 2, "SORTBY")
	add(".rr", 1, "UNIQUE")
	add("ar", 1, "TAKE DROP WRAPCOLS WRAPROWS")
	add("af", 1, "CHOOSECOLS CHOOSEROWS")
	add("arrf", 1, "EXPAND")
	add("a.", 1, "TOCOL TOROW")
	add("a.", 1, "ARRAYTOTEXT")
	add("a", 1, "HSTACK VSTACK")
	add("v", 1, "TYPE")
	add(".aa.", 1, "FORECAST.ETS")
	add("rvv", 1, "TEXTSPLIT")
	add(".v", 1, "TEXTBEFORE TEXTAFTER")
	add("..v.", 1, "WORKDAY.INTL NETWORKDAYS.INTL")
	add("..k", 1, "MATCH")
}

func init() {
	add := func(kinds string, repeat int, names string) {
		for _, name := range strings.Fields(names) {
			table[name] = Params{kinds, repeat}
		}
	}
	add("a", 1, `MDETERM MINVERSE MMULT MODE MODE.SNGL MODE.MULT SUMPRODUCT CHITEST CORREL COVAR COVARIANCE.P
		COVARIANCE.S CHISQ.TEST F.TEST FTEST INTERCEPT PEARSON RSQ SLOPE STEYX SUMX2MY2 SUMX2PY2 SUMXMY2`)
	add("aavv", 1, "PROB TTEST T.TEST")
	add("vaa", 1, "FORECAST")
	add("vaar", 1, "FORECAST.LINEAR")
	add("f", 1, "TRANSPOSE TYPE")
	add("vf", 1, "HYPERLINK")
	add("frr", 1, "IF")
	add("fr", 1, "IFERROR IFNA")
	add("fr", 2, "IFS")
	add("fr", 1, "CHOOSE")
	add("ffr", 1, "SWITCH")
	add("x", 1, "COLUMNS ROWS FREQUENCY")
	add("vxx", 1, "LOOKUP")
	add("xvv", 1, "INDEX IRR MIRR")
	add("xxss", 1, "LINEST LOGEST")
	add("xxxs", 1, "TREND GROWTH")
	add("s", 1, "N T SHEET SHEETS SINGLE")
	add("rss", 1, "DAVERAGE DCOUNT DCOUNTA DGET DMAX DMIN DPRODUCT DSTDEV DSTDEVP DSUM DVAR DVARP")
	add("srvv", 1, "GETPIVOTDATA")
	// The functions that were once an add-in default to kindScalarRef.
	add("r", 1, "GCD IMPRODUCT IMSUM LCM MULTINOMIAL")
	add("srr", 1, "XNPV")
	add("sr", 1, "FVSCHEDULE")
	add("sssr", 1, "SERIESSUM")
	add("srv", 2, "SUMIFS")
	add("ssvrv", 2, "AVERAGEIFS")
	add("svrv", 2, "COUNTIFS")
	add("rvr", 1, "AVERAGEIF")
	// Functions newer than 2007, where the default from how they are
	// calculated differs.
	add("ssvr", 1, "NETWORKDAYS.INTL WORKDAY.INTL")
	add("vsv", 1, "RANK.EQ RANK.AVG")
	add("rv", 1, "PERCENTILE.INC PERCENTILE.EXC QUARTILE.INC QUARTILE.EXC")
	add("rvv", 1, "PERCENTRANK.INC PERCENTRANK.EXC Z.TEST")
	add("r", 1, "CONCAT STDEV.P STDEV.S VAR.P VAR.S XOR FORMULATEXT ISFORMULA")
	add("rvr", 1, "TEXTJOIN")
	add("rrv", 2, "MAXIFS MINIFS")
	add("aaav", 1, "SORT")
	add("aav", 2, "SORTBY")
	add("avv", 1, "UNIQUE")
	add("xxf", 1, "FILTER")
	add("vvxsr", 1, "AGGREGATE")
	add("vxxrvv", 1, "XLOOKUP")
	add("vxvv", 1, "XMATCH")
	add("v", 1, "BAHTTEXT CEILING.MATH DAYS FLOOR.PRECISE ISOWEEKNUM NORM.DIST NUMBERVALUE SEQUENCE UNICHAR")
}
