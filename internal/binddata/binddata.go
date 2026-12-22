// Package binddata reads the data a caller gives to fill a document with: Go
// values, JSON and XML, seen as records, lists and single values. Members are
// found by name without regard to case when none is spelt exactly so.
package binddata

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
)

// Record is data with named members. A value that implements it is read
// through it rather than by its fields.
type Record interface {
	Field(name string) (any, bool)
}

// XMLData is data read from an XML document by [XML].
type XMLData struct{ root markup.Node }

// XML reads data from an XML document, which has no document type definition.
// The attributes and child elements of the root element are the data's
// members, elements that repeat under one name are a list, and an element with
// neither attributes nor children is its text.
func XML(document []byte, opts ...markup.Option) (XMLData, error) {
	d, err := markup.Parse(document, opts...)
	if err != nil {
		return XMLData{}, err
	}
	return XMLData{d.Root()}, nil
}

// Root returns the root element of the document.
func (x XMLData) Root() markup.Node { return x.root }

// Kind says what a value is.
type Kind uint8

// The kinds of value.
const (
	Null Kind = iota
	Text
	Number
	Bool
	Time
	Bytes
	Object // a record
	List
)

// Value is a piece of the caller's data.
type Value struct {
	Kind  Kind
	Str   string
	Num   float64
	Bool  bool
	Time  time.Time
	Bytes []byte

	items []any
	get   func(name string) (any, bool)
	max   int
}

// maxDepth stops a pointer chain that leads back to itself.
const maxDepth = 100

// Of reads x. A list, including what an iter.Seq yields, holds at most max
// items; a longer one fails with a [*diag.LimitError] named limit.
func Of(x any, max int) (Value, error) { return of(x, max, 0) }

func tooLong(max int) error { return &diag.LimitError{Limit: "MaxRecords", Max: int64(max)} }

func scalar(k Kind, s string) Value { return Value{Kind: k, Str: s} }

func number(f float64) Value {
	return Value{Kind: Number, Num: f, Str: strconv.FormatFloat(f, 'f', -1, 64)}
}

func boolean(b bool) Value {
	if b {
		return Value{Kind: Bool, Bool: true, Str: "TRUE"}
	}
	return Value{Kind: Bool, Str: "FALSE"}
}

func list(items []any, max int) (Value, error) {
	if len(items) > max {
		return Value{}, tooLong(max)
	}
	return Value{Kind: List, items: items, max: max}, nil
}

func object(max int, get func(string) (any, bool)) Value {
	return Value{Kind: Object, get: get, max: max}
}

func unreadable(what string) error {
	return diag.NewError(diag.ErrInvalid, "data.unreadable", diag.Location{}, what)
}

func of(x any, max, depth int) (Value, error) {
	if depth > maxDepth {
		return Value{}, unreadable("the data nests too deeply")
	}
	switch x := x.(type) {
	case nil:
		return Value{}, nil
	case Value:
		return x, nil
	case string:
		return scalar(Text, x), nil
	case bool:
		return boolean(x), nil
	case int:
		return number(float64(x)), nil
	case float64:
		return number(x), nil
	case time.Time:
		return Value{Kind: Time, Time: x}, nil
	case []byte:
		return Value{Kind: Bytes, Bytes: x}, nil
	case json.RawMessage:
		dec := json.NewDecoder(bytes.NewReader(x))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return Value{}, unreadable("the data is not JSON: " + err.Error())
		}
		return of(v, max, depth)
	case json.Number:
		f, err := strconv.ParseFloat(string(x), 64)
		if err != nil {
			return scalar(Text, string(x)), nil
		}
		return Value{Kind: Number, Num: f, Str: string(x)}, nil
	case XMLData:
		return element(x.root, max, true), nil
	case xmlNode:
		return element(x.n, max, false), nil
	case Record:
		if v := reflect.ValueOf(x); v.Kind() == reflect.Pointer && v.IsNil() {
			return Value{}, nil
		}
		return object(max, x.Field), nil
	case map[string]any:
		return object(max, func(name string) (any, bool) {
			if v, ok := x[name]; ok {
				return v, true
			}
			for _, k := range slices.Sorted(maps.Keys(x)) {
				if strings.EqualFold(k, name) {
					return x[k], true
				}
			}
			return nil, false
		}), nil
	case []any:
		return list(x, max)
	}
	return reflected(reflect.ValueOf(x), max, depth)
}

func reflected(v reflect.Value, max, depth int) (Value, error) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return Value{}, nil
		}
		return of(v.Elem().Interface(), max, depth+1)
	case reflect.Bool:
		return boolean(v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if s, ok := v.Interface().(fmt.Stringer); ok && v.Type().PkgPath() != "time" {
			return scalar(Text, s.String()), nil
		}
		return number(float64(v.Int())), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return number(float64(v.Uint())), nil
	case reflect.Float32, reflect.Float64:
		if f := v.Float(); !math.IsNaN(f) && !math.IsInf(f, 0) {
			return number(f), nil
		}
		return Value{}, nil
	case reflect.String:
		return scalar(Text, v.String()), nil
	}
	if m, ok := v.Interface().(encoding.TextMarshaler); ok {
		b, err := m.MarshalText()
		if err != nil {
			return Value{}, fmt.Errorf("onedocument: reading data: %w", err)
		}
		return scalar(Text, string(b)), nil
	}
	switch v.Kind() {
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			b := make([]byte, v.Len())
			reflect.Copy(reflect.ValueOf(b), v)
			return Value{Kind: Bytes, Bytes: b}, nil
		}
		if v.Len() > max {
			return Value{}, tooLong(max)
		}
		items := make([]any, v.Len())
		for i := range items {
			items[i] = v.Index(i).Interface()
		}
		return list(items, max)
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			break
		}
		return object(max, func(name string) (any, bool) {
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
		}), nil
	case reflect.Struct:
		return object(max, func(name string) (any, bool) { return structField(v, name) }), nil
	case reflect.Func:
		if v.IsNil() {
			return Value{}, nil
		}
		if items, ok, err := sequence(v, max); ok {
			if err != nil {
				return Value{}, err
			}
			return list(items, max)
		}
	}
	return Value{}, diag.NewError(diag.ErrUnsupported, "data.unreadable", diag.Location{}, "data of type "+v.Type().String()+" cannot be read")
}

// structField finds an exported field by its `template` tag, the tag templates
// use, or else by its name.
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

// sequence reads an iter.Seq.
func sequence(v reflect.Value, max int) (items []any, ok bool, err error) {
	t := v.Type()
	if t.NumIn() != 1 || t.NumOut() != 0 {
		return nil, false, nil
	}
	y := t.In(0)
	if y.Kind() != reflect.Func || y.NumIn() != 1 || y.NumOut() != 1 || y.Out(0).Kind() != reflect.Bool {
		return nil, false, nil
	}
	long := false
	yield := reflect.MakeFunc(y, func(args []reflect.Value) []reflect.Value {
		more := len(items) < max
		if more {
			items = append(items, args[0].Interface())
		} else {
			long = true
		}
		return []reflect.Value{reflect.ValueOf(more).Convert(y.Out(0))}
	})
	v.Call([]reflect.Value{yield})
	if long {
		return nil, true, tooLong(max)
	}
	return items, true, nil
}

type xmlNode struct{ n markup.Node }

// element reads an XML element. One with neither attributes nor children is
// its text; the root is always a record.
func element(n markup.Node, max int, root bool) Value {
	if n.IsZero() {
		return Value{}
	}
	simple := n.FirstElement().IsZero()
	attributed := false
	for a := range n.Attrs() {
		if a.Name.Space != markup.XMLNSNamespace {
			attributed = true
		}
	}
	get := func(name string) (any, bool) {
		// An exact spelling wins over one that differs in case.
		for _, same := range []func(a, b string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
			for a := range n.Attrs() {
				if a.Name.Space != markup.XMLNSNamespace && same(a.Name.Local, name) {
					return a.Value, true
				}
			}
			var found []any
			for c := range n.Elements() {
				if same(c.LocalName(), name) {
					found = append(found, xmlNode{c})
				}
			}
			switch len(found) {
			case 0:
			case 1:
				return found[0], true
			default:
				return found, true
			}
		}
		return nil, false
	}
	v := object(max, get)
	if simple && !root {
		v.Kind, v.Str = Text, n.Text()
		if !attributed {
			v.get = nil
		}
	}
	return v
}

// Field returns the member of a record. It reports false when the value has no
// member of that name.
func (v Value) Field(name string) (Value, bool, error) {
	if v.get == nil {
		return Value{}, false, nil
	}
	x, ok := v.get(name)
	if !ok {
		return Value{}, false, nil
	}
	out, err := of(x, v.max, 0)
	return out, true, err
}

// Len returns the number of items of a list.
func (v Value) Len() int { return len(v.items) }

// Index returns item i of a list, counting from zero.
func (v Value) Index(i int) (Value, error) { return of(v.items[i], v.max, 0) }

// String returns a single value as text; a record, a list and bytes have none.
func (v Value) String() string {
	switch v.Kind {
	case Text, Number, Bool:
		return v.Str
	case Time:
		if h, m, s := v.Time.Clock(); h == 0 && m == 0 && s == 0 {
			return v.Time.Format("2006-01-02")
		}
		return v.Time.Format("2006-01-02T15:04:05")
	}
	return ""
}
