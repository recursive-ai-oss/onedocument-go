package template

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/spreadsheet"
)

// Record is data with named members. A value that implements it is read
// through it rather than by its fields.
type Record interface {
	// Field returns the member of that name, ignoring case when no member is
	// spelt exactly so, and false when there is none.
	Field(name string) (any, bool)
}

type valueKind uint8

const (
	vNull valueKind = iota
	vNumber
	vText
	vBool
	vDate
	vRecord
	vList
	vBytes
)

// value is a piece of the data as templates see it.
type value struct {
	kind valueKind
	num  float64 // number, boolean, or the serial of a date
	str  string  // text, or a number or date as it prints
	b    []byte
	rec  *record
	list []value
}

// record reads members on demand and remembers them, so that a sequence that
// can be read only once is read only once.
type record struct {
	get   func(name string) (any, bool)
	cache map[string]member
}

type member struct {
	v  value
	ok bool
}

// maxDataDepth stops a slice that holds itself.
const maxDataDepth = 100

// source converts the caller's data. It is used by one rendering.
type source struct {
	maxRows int
	err     error // the first problem, which stops the rendering
	lifted  int   // members collected from collections, not yet counted
}

func (s *source) fail(err error) {
	if s.err == nil {
		s.err = err
	}
}

func (s *source) tooLong() value {
	s.fail(limitError("MaxRows", int64(s.maxRows)))
	return value{}
}

func (s *source) field(r *record, name string) (value, bool) {
	if m, ok := r.cache[name]; ok {
		return m.v, m.ok
	}
	x, ok := r.get(name)
	var v value
	if ok {
		v = s.convert(x, 0)
	}
	if r.cache == nil {
		r.cache = map[string]member{}
	}
	r.cache[name] = member{v, ok}
	return v, ok
}

func number(f float64) value { return value{kind: vNumber, num: f, str: calc.FormatNumber(f)} }
func text(s string) value    { return value{kind: vText, str: s} }
func boolean(b bool) value {
	if b {
		return value{kind: vBool, num: 1, str: "TRUE"}
	}
	return value{kind: vBool, str: "FALSE"}
}

var excelEpoch = time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)

// date is a time of day and date as written, with no time zone: formulas see
// its serial number in the 1900 date system.
func date(t time.Time) value {
	y, m, d := t.Date()
	h, mi, sec := t.Clock()
	day := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	serial := float64((day.Unix() - excelEpoch.Unix()) / 86400)
	if serial < 61 {
		serial-- // the 1900 system has a 29 February 1900
	}
	secs := float64(h*3600+mi*60+sec) + float64(t.Nanosecond())/1e9
	out := fmt.Sprintf("%04d-%02d-%02d", y, m, d)
	if secs != 0 {
		out += fmt.Sprintf("T%02d:%02d:%02d", h, mi, sec)
	}
	return value{kind: vDate, num: serial + secs/86400, str: out}
}

func (s *source) convert(x any, depth int) value {
	if depth > maxDataDepth {
		s.fail(limitError("data depth", maxDataDepth))
		return value{}
	}
	switch x := x.(type) {
	case nil:
		return value{}
	case value:
		return x
	case string:
		return text(x)
	case bool:
		return boolean(x)
	case int:
		return number(float64(x))
	case int64:
		return number(float64(x))
	case float64:
		return number(x)
	case time.Time:
		return date(x)
	case []byte:
		return value{kind: vBytes, b: x}
	case json.RawMessage:
		dec := json.NewDecoder(bytes.NewReader(x))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			s.fail(diag.NewError(diag.ErrInvalid, "template.data", diag.Location{}, "the data is not JSON: "+err.Error()))
			return value{}
		}
		return s.convert(v, depth)
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil {
			return text(string(x))
		}
		return number(f)
	case Data:
		return s.xmlValue(&xmlElement{x.Root()})
	case spreadsheet.SQLRows:
		if isNil(x) {
			return value{}
		}
		return s.rows(x)
	case *xmlElement:
		return s.xmlValue(x)
	case Record:
		if isNil(x) {
			return value{}
		}
		return value{kind: vRecord, rec: &record{get: x.Field}}
	case map[string]any:
		return value{kind: vRecord, rec: &record{get: func(name string) (any, bool) {
			if v, ok := x[name]; ok {
				return v, true
			}
			for _, k := range slices.Sorted(maps.Keys(x)) {
				if strings.EqualFold(k, name) {
					return x[k], true
				}
			}
			return nil, false
		}}}
	case []any:
		if len(x) > s.maxRows {
			return s.tooLong()
		}
		list := make([]value, len(x))
		for i, e := range x {
			list[i] = s.convert(e, depth+1)
		}
		return value{kind: vList, list: list}
	case io.Reader:
		if isNil(x) {
			return value{}
		}
		limit := int64(64 << 20)
		b, err := io.ReadAll(io.LimitReader(x, limit+1))
		if err != nil {
			s.fail(fmt.Errorf("onedocument: reading template data: %w", err))
		} else if int64(len(b)) > limit {
			s.fail(limitError("data stream size", limit))
		}
		return value{kind: vBytes, b: b}
	}
	return s.reflected(reflect.ValueOf(x), depth)
}

func isNil(x any) bool {
	v := reflect.ValueOf(x)
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan, reflect.Interface:
		return v.IsNil()
	}
	return false
}

func (s *source) reflected(v reflect.Value, depth int) value {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return value{}
		}
		return s.convert(v.Elem().Interface(), depth+1)
	case reflect.Bool:
		return boolean(v.Bool())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if t, ok := v.Interface().(fmt.Stringer); ok && v.Type().PkgPath() != "time" {
			return text(t.String())
		}
		return number(float64(v.Int()))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return number(float64(v.Uint()))
	case reflect.Float32, reflect.Float64:
		f := v.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return value{kind: vNumber, num: f, str: "#NUM!"}
		}
		return number(f)
	case reflect.String:
		return text(v.String())
	}
	if m, ok := v.Interface().(encoding.TextMarshaler); ok {
		b, err := m.MarshalText()
		if err != nil {
			s.fail(fmt.Errorf("onedocument: reading template data: %w", err))
		}
		return text(string(b))
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return value{kind: vList}
		}
		if v.Type().Elem().Kind() == reflect.Uint8 {
			b := make([]byte, v.Len())
			reflect.Copy(reflect.ValueOf(b), v)
			return value{kind: vBytes, b: b}
		}
		if v.Len() > s.maxRows {
			return s.tooLong()
		}
		list := make([]value, v.Len())
		for i := range list {
			list[i] = s.convert(v.Index(i).Interface(), depth+1)
		}
		return value{kind: vList, list: list}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			break
		}
		return value{kind: vRecord, rec: &record{get: func(name string) (any, bool) {
			if e := v.MapIndex(reflect.ValueOf(name).Convert(v.Type().Key())); e.IsValid() {
				return e.Interface(), true
			}
			keys := v.MapKeys()
			slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(a.String(), b.String()) })
			for _, k := range keys {
				if strings.EqualFold(k.String(), name) {
					return v.MapIndex(k).Interface(), true
				}
			}
			return nil, false
		}}}
	case reflect.Struct:
		return value{kind: vRecord, rec: &record{get: func(name string) (any, bool) { return structField(v, name) }}}
	case reflect.Func:
		if v.IsNil() {
			return value{}
		}
		if list, ok := s.sequence(v, depth); ok {
			return list
		}
	}
	s.fail(diag.NewError(diag.ErrUnsupported, "template.data", diag.Location{}, "templates cannot read data of type "+v.Type().String()))
	return value{}
}

// structField finds an exported field, by its `template` tag or else its
// name.
func structField(v reflect.Value, name string) (any, bool) {
	fields := reflect.VisibleFields(v.Type())
	found := -1
	for i, f := range fields {
		if !f.IsExported() || f.Anonymous {
			continue
		}
		n := f.Name
		if tag, _, _ := strings.Cut(f.Tag.Get("template"), ","); tag == "-" {
			continue
		} else if tag != "" {
			n = tag
		}
		if n == name {
			found = i
			break
		}
		if found < 0 && strings.EqualFold(n, name) {
			found = i
		}
	}
	if found < 0 {
		return nil, false
	}
	f, err := v.FieldByIndexErr(fields[found].Index)
	if err != nil {
		return nil, true // a nil embedded pointer: the member is null
	}
	return f.Interface(), true
}

// rows reads the rows of a query as a sequence of records with a member for
// each column.
func (s *source) rows(rows spreadsheet.SQLRows) value {
	fail := func(err error) value {
		s.fail(fmt.Errorf("onedocument: reading template data: %w", err))
		return value{}
	}
	names, err := rows.Columns()
	if err != nil {
		return fail(err)
	}
	columns := make(map[string]int, len(names))
	for i, n := range names {
		if _, taken := columns[n]; !taken {
			columns[n] = i
		}
	}
	list := []value{}
	for rows.Next() {
		if len(list) >= s.maxRows {
			return s.tooLong()
		}
		values, dest := make([]any, len(names)), make([]any, len(names))
		for i := range dest {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return fail(err)
		}
		// Some drivers give text as bytes.
		for i, v := range values {
			if b, ok := v.([]byte); ok && utf8.Valid(b) {
				values[i] = string(b)
			}
		}
		list = append(list, value{kind: vRecord, rec: &record{get: func(name string) (any, bool) {
			i, ok := columns[name]
			for j := 0; !ok && j < len(names); j++ {
				i, ok = j, strings.EqualFold(names[j], name)
			}
			if !ok {
				return nil, false
			}
			return values[i], true
		}}})
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return value{kind: vList, list: list}
}

// sequence reads an iter.Seq.
func (s *source) sequence(v reflect.Value, depth int) (value, bool) {
	t := v.Type()
	if t.NumIn() != 1 || t.NumOut() != 0 {
		return value{}, false
	}
	y := t.In(0)
	if y.Kind() != reflect.Func || y.NumIn() != 1 || y.NumOut() != 1 || y.Out(0).Kind() != reflect.Bool {
		return value{}, false
	}
	var items []any
	long := false
	yield := reflect.MakeFunc(y, func(args []reflect.Value) []reflect.Value {
		more := len(items) < s.maxRows
		if more {
			items = append(items, args[0].Interface())
		} else {
			long = true
		}
		return []reflect.Value{reflect.ValueOf(more).Convert(y.Out(0))}
	})
	v.Call([]reflect.Value{yield})
	if long {
		return s.tooLong(), true
	}
	return s.convert(items, depth), true
}

// lift returns the member of every item of a collection: a member that is
// itself a collection is flattened by one level.
func (s *source) lift(list []value, name string) (value, bool) {
	out := make([]value, 0, len(list))
	found := false
	for _, item := range list {
		if item.kind != vRecord {
			out = append(out, value{})
			continue
		}
		v, ok := s.field(item.rec, name)
		found = found || ok
		if v.kind == vList {
			out = append(out, v.list...)
		} else {
			out = append(out, v)
		}
		if len(out) > s.maxRows {
			return s.tooLong(), true
		}
	}
	s.lifted += len(out)
	if !found {
		if strings.EqualFold(name, "length") || strings.EqualFold(name, "count") {
			return number(float64(len(list))), true
		}
		if len(list) > 0 {
			return value{}, false
		}
	}
	return value{kind: vList, list: out}, true
}

// path follows the members after the first name. It reports false for data
// that is not there; a path through null is null.
func (s *source) path(v value, parts []string) (value, bool) {
	for _, p := range parts {
		var ok bool
		switch v.kind {
		case vNull:
			return value{}, true
		case vRecord:
			v, ok = s.field(v.rec, p)
		case vList:
			v, ok = s.lift(v.list, p)
		}
		if !ok {
			return value{}, false
		}
	}
	return v, true
}

// printed is the text a value prints as.
func (v value) printed(depth int) string {
	switch v.kind {
	case vNull, vRecord, vBytes:
		return ""
	case vList:
		if depth > 8 {
			return ""
		}
		var b strings.Builder
		for i, e := range v.list {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(e.printed(depth + 1))
			if b.Len() > 1<<26 {
				break
			}
		}
		return b.String()
	}
	return v.str
}

func (v value) truthy() bool {
	switch v.kind {
	case vNumber, vBool:
		return v.num != 0
	case vText:
		return v.str != ""
	case vDate, vRecord:
		return true
	case vList:
		return len(v.list) > 0
	case vBytes:
		return len(v.b) > 0
	}
	return false
}

// scalar is a value as formulas see it.
func (v value) scalar() calc.Value {
	switch v.kind {
	case vNull:
		return calc.Value{}
	case vNumber, vDate:
		return calc.NumberValue(v.num)
	case vText:
		if v.b != nil { // text of XML data that reads as a number
			return calc.NumberValue(v.num)
		}
		return calc.TextValue(v.str)
	case vBool:
		return calc.BoolValue(v.num != 0)
	}
	return calc.ErrorValue(calc.ErrorValueError)
}

// formulaValue is a value as formulas see it, a collection being an array with
// a row for each item. It reports false when the array would be too large.
func (v value) formulaValue(maxCells int) (calc.Value, bool) {
	if v.kind != vList {
		return v.scalar(), true
	}
	rows, cols := len(v.list), 1
	for _, e := range v.list {
		if e.kind == vList {
			cols = max(cols, len(e.list))
		}
	}
	if rows == 0 {
		return calc.ArrayValue(calc.NewArray(1, 1)), true
	}
	if rows > maxCells/cols {
		return calc.Value{}, false
	}
	a := calc.NewArray(rows, cols)
	for r, e := range v.list {
		if e.kind == vList {
			for c, x := range e.list {
				a.Set(r, c, x.scalar())
			}
		} else {
			a.Set(r, 0, e.scalar())
		}
	}
	return calc.ArrayValue(a), true
}

// fromFormula is the result of a formula as data.
func fromFormula(v calc.Value) value {
	switch v.Kind() {
	case calc.KindNumber:
		f, _ := calc.ToNumber(v, calc.NumberContext{})
		return number(f)
	case calc.KindText:
		s, _ := calc.ToText(v)
		return text(s)
	case calc.KindBool:
		b, _ := calc.ToBool(v)
		return boolean(b)
	case calc.KindError:
		_, code := calc.ToText(v)
		return text(code.String())
	case calc.KindArray:
		a := v.Array()
		list := make([]value, 0, a.Rows()*a.Columns())
		for r := range a.Rows() {
			for c := range a.Columns() {
				list = append(list, fromFormula(a.At(r, c)))
			}
		}
		return value{kind: vList, list: list}
	}
	return value{}
}
