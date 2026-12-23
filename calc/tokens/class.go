package tokens

import "recursiveai.org/go/onedocument/calc"

import "strings"

// Every operand token has a class: reference, value or array ([MS-XLS]
// 2.5.198.25, [MS-XLSB] 2.5.98.36). It depends on the parameter the operand
// stands in and on what surrounds that parameter. The kinds below were read
// back from the tokens of files saved by desktop Excel 16.0.

// The kinds of parameter. Each letter gives the class of a reference and the
// class of anything else (a function's result, an array constant), and what
// an array formula changes.
const (
	// kindValue wants one value: value and value, whatever the formula.
	kindValue = 'v'
	// kindRef takes references: reference and value. In an array formula the
	// expressions are arrays.
	kindRef = 'r'
	// kindScalarRef is kindRef that an array formula does not change.
	kindScalarRef = 's'
	// kindArray wants arrays: everything is an array.
	kindArray = 'a'
	// kindRefArray keeps references, and works expressions out as arrays.
	kindRefArray = 'x'
	// kindFollow is kindValue in a cell formula and kindArray in an array
	// formula, as the condition of IF. An array around it in a cell formula
	// does not reach it: SUMPRODUCT(IF(...)) has to be entered as an array.
	kindFollow = 'f'
)

// operandClass is how tokens are classed in one place of a formula.
type operandClass struct {
	ref, val byte // the class of a reference, and of anything else
	inArray  bool // inside an expression that is worked out as an array
	inCall   bool // inside a function, where array constants are arrays
}

var (
	valueOperand = operandClass{ref: classValue, val: classValue}
	arrayOperand = operandClass{ref: classArray, val: classArray, inArray: true}
)

// param returns the classes inside a parameter of a function that stands at o.
func (o operandClass) param(kind byte, arrayFormula bool) operandClass {
	p := o.paramClass(kind, arrayFormula)
	p.inCall = true
	return p
}

func (o operandClass) paramClass(kind byte, arrayFormula bool) operandClass {
	array := o.inArray
	switch kind {
	case kindArray:
		return arrayOperand
	case kindRefArray:
		return operandClass{ref: classRef, val: classArray, inArray: true}
	case kindFollow:
		if arrayFormula {
			return arrayOperand
		}
		return valueOperand
	case kindRef:
		array = array || arrayFormula
	case kindScalarRef:
	default:
		if array {
			return arrayOperand
		}
		return valueOperand
	}
	if array {
		return operandClass{ref: classRef, val: classArray, inArray: true}
	}
	return operandClass{ref: classRef, val: classValue}
}

// operator returns the classes of the operands of an operator at o: they are
// all expressions of the class o wants.
func (o operandClass) operator() operandClass {
	return operandClass{ref: o.val, val: o.val, inArray: o.inArray, inCall: o.inCall}
}

// paramKinds lists the kinds of the parameters of the functions that differ
// from the default; the last repeat kinds repeat for further arguments.
type paramKinds struct {
	kinds  string
	repeat int
}

var tokenKinds = map[string]paramKinds{}

func init() {
	add := func(kinds string, repeat int, names string) {
		for _, name := range strings.Fields(names) {
			tokenKinds[name] = paramKinds{kinds, repeat}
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

// markedVolatile are functions that files mark volatile although their result
// is kept here until what they read changes.
var markedVolatile = map[string]bool{"SHEET": true, "SHEETS": true, "FORMULATEXT": true}

// referenceFunctions can return a reference, so their token has the reference
// class where a reference is wanted.
var referenceFunctions = map[string]bool{"IF": true, "CHOOSE": true, "INDEX": true, "OFFSET": true, "INDIRECT": true}

// addIn reports the functions that came with the Analysis ToolPak. BIFF8
// calls them by name in an add-in book; XLSB has numbers for them.
func (f *tokenFunc) addIn() bool { return f.id >= 0x0180 && f.id <= 0x01DC }

// parameterKind returns the kind of parameter i of the function name. f is
// its entry in the function table, or nil.
func parameterKind(name string, f *tokenFunc, i int) byte {
	if k, ok := tokenKinds[name]; ok {
		n := len(k.kinds)
		if i < n {
			return k.kinds[i]
		}
		r := min(k.repeat, n)
		return k.kinds[n-r+(i-n)%r]
	}
	b, _ := builtins.Lookup(name)
	switch {
	case f != nil && f.addIn():
		return kindScalarRef
	case f != nil && f.class(i) == 'v':
		return kindValue
	case f == nil && b != nil && argKind(b, i) == calc.ArgScalar:
		return kindValue
	}
	return kindRef
}

// builtins finds the functions of package calc: a nil registry has no others.
var builtins *calc.Registry

// argKind is the kind of argument i of f: the last Repeat kinds repeat.
func argKind(f *calc.Function, i int) calc.ArgKind {
	n := len(f.Params)
	switch {
	case n == 0:
		return calc.ArgScalar
	case i < n:
		return f.Params[i]
	}
	r := min(max(f.Repeat, 1), n)
	return f.Params[n-r+(i-n)%r]
}
