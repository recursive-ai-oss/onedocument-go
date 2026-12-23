package calc

import (
	"math"
	"strings"
)

// Sheet limits of the current Excel grid.
const (
	// MaxRows is the number of rows of a sheet.
	MaxRows = 1048576
	// MaxColumns is the number of columns of a sheet (column XFD).
	MaxColumns = 16384
	// MaxTextLength is the longest text a value may hold, counted in UTF-16
	// code units. An operation that would build a longer text gives #VALUE!.
	MaxTextLength = 32767
)

// Kind says what a [Value] holds.
type Kind uint8

// The kinds of value. The zero Kind is KindBlank.
const (
	KindBlank Kind = iota
	KindNumber
	KindText
	KindBool
	KindError
	KindArray
	KindReference
	KindLambda
)

var kindNames = [...]string{"blank", "number", "text", "boolean", "error", "array", "reference", "lambda"}

// String returns the lower-case name of the kind.
func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "invalid"
}

// ErrorCode is one of Excel's error values. The zero ErrorCode means "no
// error" and is what conversions return when they succeed.
type ErrorCode uint8

// The error values of current Excel.
const (
	ErrorNull        ErrorCode = iota + 1 // #NULL!
	ErrorDiv0                             // #DIV/0!
	ErrorValueError                       // #VALUE!
	ErrorRef                              // #REF!
	ErrorName                             // #NAME?
	ErrorNum                              // #NUM!
	ErrorNA                               // #N/A
	ErrorGettingData                      // #GETTING_DATA
	ErrorSpill                            // #SPILL!
	ErrorCalc                             // #CALC!
	ErrorField                            // #FIELD!
	ErrorBlocked                          // #BLOCKED!
	ErrorConnect                          // #CONNECT!
	ErrorBusy                             // #BUSY!
	ErrorUnknown                          // #UNKNOWN!
	ErrorPython                           // #PYTHON!
	ErrorExternal                         // #EXTERNAL!
)

var errorNames = [...]string{"", "#NULL!", "#DIV/0!", "#VALUE!", "#REF!", "#NAME?", "#NUM!", "#N/A",
	"#GETTING_DATA", "#SPILL!", "#CALC!", "#FIELD!", "#BLOCKED!", "#CONNECT!", "#BUSY!", "#UNKNOWN!", "#PYTHON!", "#EXTERNAL!"}

// String returns the text Excel shows for the error, such as "#DIV/0!". The
// zero code gives the empty string.
func (e ErrorCode) String() string {
	if int(e) < len(errorNames) {
		return errorNames[e]
	}
	return "#UNKNOWN!"
}

// Value is the result of a formula, or the content of a cell. The zero Value
// is a blank. Values are small and are passed by value; they must not be
// compared with ==.
type Value struct {
	kind    Kind
	missing bool
	code    ErrorCode
	num     float64
	str     string
	obj     any
}

// NumberValue returns a number. Dates and times are numbers too (serial
// days). NaN and the infinities give #NUM!, and numbers too small to be
// represented with full precision become 0, as in Excel.
func NumberValue(f float64) Value {
	if f != f || math.IsInf(f, 0) {
		return ErrorValue(ErrorNum)
	}
	if f < smallestNormal && f > -smallestNormal {
		f = 0
	}
	return Value{kind: KindNumber, num: f}
}

const smallestNormal = 0x1p-1022

// TextValue returns a text value. The length limit [MaxTextLength] is applied
// by the operations that build text, not here.
func TextValue(s string) Value { return Value{kind: KindText, str: s} }

// BoolValue returns TRUE or FALSE.
func BoolValue(b bool) Value {
	v := Value{kind: KindBool}
	if b {
		v.num = 1
	}
	return v
}

// ErrorValue returns an error value. The zero code gives #VALUE!.
func ErrorValue(code ErrorCode) Value {
	if code == 0 {
		code = ErrorValueError
	}
	return Value{kind: KindError, code: code}
}

// ArrayValue returns an array. A nil or empty array gives #CALC!, which is
// what Excel reports for an empty array.
func ArrayValue(a *Array) Value {
	if a == nil || a.rows == 0 || a.cols == 0 {
		return ErrorValue(ErrorCalc)
	}
	return Value{kind: KindArray, obj: a}
}

// ReferenceValue returns a reference to one or more areas. No areas gives
// #REF!. The slice is not copied.
func ReferenceValue(areas ...Area) Value {
	if len(areas) == 0 {
		return ErrorValue(ErrorRef)
	}
	return Value{kind: KindReference, obj: areas}
}

func lambdaValue(l *Lambda) Value { return Value{kind: KindLambda, obj: l} }

// missingValue is what a function receives for an omitted argument.
var missingValue = Value{missing: true}

// Kind returns what the value holds.
func (v Value) Kind() Kind { return v.kind }

// IsBlank reports whether the value is blank (which includes an omitted
// argument).
func (v Value) IsBlank() bool { return v.kind == KindBlank }

// IsMissing reports whether the value stands for an argument left empty in a
// call, as the second one in F(1,,3).
func (v Value) IsMissing() bool { return v.missing }

// IsError reports whether the value is an error.
func (v Value) IsError() bool { return v.kind == KindError }

// Num returns the number of a number value, 1 or 0 for TRUE or FALSE, and 0
// for every other kind. It does not convert text; see [ToNumber].
func (v Value) Num() float64 { return v.num }

// Str returns the text of a text value and "" for every other kind; see
// [ToText] for conversion.
func (v Value) Str() string { return v.str }

// Bool reports whether the value is TRUE or a number other than zero.
func (v Value) Bool() bool { return v.num != 0 }

// Err returns the error code of an error value and 0 otherwise.
func (v Value) Err() ErrorCode { return v.code }

// Array returns the array of an array value and nil otherwise.
func (v Value) Array() *Array {
	a, _ := v.obj.(*Array)
	return a
}

// Areas returns the areas of a reference and nil otherwise. The caller must
// not change the slice.
func (v Value) Areas() []Area {
	a, _ := v.obj.([]Area)
	return a
}

// Lambda returns the function of a lambda value and nil otherwise.
func (v Value) Lambda() *Lambda {
	l, _ := v.obj.(*Lambda)
	return l
}

// String describes the value for messages and tests: numbers and booleans as
// the formula language writes them, text in double quotes, arrays as array
// constants.
func (v Value) String() string {
	switch v.kind {
	case KindNumber:
		return FormatNumber(v.num)
	case KindText:
		return `"` + strings.ReplaceAll(v.str, `"`, `""`) + `"`
	case KindBool:
		if v.num != 0 {
			return "TRUE"
		}
		return "FALSE"
	case KindError:
		return v.code.String()
	case KindArray:
		a := v.Array()
		var b strings.Builder
		b.WriteByte('{')
		for r := range a.rows {
			if r > 0 {
				b.WriteByte(';')
			}
			for c := range a.cols {
				if c > 0 {
					b.WriteByte(',')
				}
				if b.Len() > 4096 {
					return b.String() + "...}"
				}
				b.WriteString(a.At(r, c).String())
			}
		}
		b.WriteByte('}')
		return b.String()
	case KindReference:
		parts := make([]string, len(v.Areas()))
		for i, a := range v.Areas() {
			parts[i] = a.String()
		}
		return strings.Join(parts, ",")
	case KindLambda:
		return "LAMBDA"
	}
	return ""
}

// Array is a rectangular block of scalar values, stored row by row. Rows and
// columns are numbered from 0. Arrays never contain arrays, references or
// lambdas.
//
// An array that has been handed to the evaluator or returned by it must not
// be changed.
type Array struct {
	rows, cols int
	data       []Value
}

// NewArray returns an array of blanks. It returns nil when either size is
// less than 1. It does not apply the evaluator's limit; functions use
// [Call.NewArray].
func NewArray(rows, cols int) *Array {
	if rows < 1 || cols < 1 {
		return nil
	}
	return &Array{rows: rows, cols: cols, data: make([]Value, rows*cols)}
}

// ArrayOf returns an array of rows of the given width holding values in row
// order. It returns nil when the values don't fill whole rows. The slice is
// not copied.
func ArrayOf(cols int, values ...Value) *Array {
	if cols < 1 || len(values) == 0 || len(values)%cols != 0 {
		return nil
	}
	return &Array{rows: len(values) / cols, cols: cols, data: values}
}

// Rows returns the number of rows.
func (a *Array) Rows() int { return a.rows }

// Columns returns the number of columns.
func (a *Array) Columns() int { return a.cols }

// At returns the element at row r and column c. It panics when out of range.
func (a *Array) At(r, c int) Value {
	if uint(r) >= uint(a.rows) || uint(c) >= uint(a.cols) {
		panic("calc: array index out of range")
	}
	return a.data[r*a.cols+c]
}

// Set stores a scalar at row r and column c. It panics when out of range.
func (a *Array) Set(r, c int, v Value) {
	if uint(r) >= uint(a.rows) || uint(c) >= uint(a.cols) {
		panic("calc: array index out of range")
	}
	a.data[r*a.cols+c] = v
}

// broadcast returns the element that position (r, c) of a larger result takes
// from a: a single row or column repeats, and positions beyond a shorter
// array are #N/A.
func (a *Array) broadcast(r, c int) Value {
	if a.rows == 1 {
		r = 0
	}
	if a.cols == 1 {
		c = 0
	}
	if r >= a.rows || c >= a.cols {
		return ErrorValue(ErrorNA)
	}
	return a.data[r*a.cols+c]
}
