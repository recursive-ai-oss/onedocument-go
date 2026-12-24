package tokens

import (
	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/internal/funcclass"
)

// Every operand token has a class: reference, value or array ([MS-XLS]
// 2.5.198.25, [MS-XLSB] 2.5.98.36). It depends on the parameter the operand
// stands in, whose kind internal/funcclass lists, and on what surrounds that
// parameter.

const (
	kindValue     = funcclass.Value
	kindRef       = funcclass.Ref
	kindScalarRef = funcclass.ScalarRef
	kindArray     = funcclass.Array
	kindRefArray  = funcclass.RefArray
	kindFollow    = funcclass.Follow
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
	if k := funcclass.Of(name).Kind(i); k != 0 {
		return k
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
