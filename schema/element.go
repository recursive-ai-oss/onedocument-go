package schema

import "recursiveai.org/go/onedocument/markup"

// StringElement is a view of an element whose content is a string.
type StringElement struct{ Node markup.Node }

// Value returns the content.
func (v StringElement) Value() string { return v.Node.Text() }

// SetValue replaces the content.
func (v StringElement) SetValue(s string) error { return SetText(v.Node, s) }

// BoolElement is a view of an element whose content is a boolean.
type BoolElement struct{ Node markup.Node }

// Value returns the content and whether it is a boolean.
func (v BoolElement) Value() (bool, bool) { return ParseBool(v.Node.Text()) }

// SetValue replaces the content, writing "true" or "false".
func (v BoolElement) SetValue(b bool) error {
	if b {
		return v.Node.SetText("true")
	}
	return v.Node.SetText("false")
}

// IntElement is a view of an element whose content is an integer.
type IntElement struct{ Node markup.Node }

// Value returns the content and whether it is an integer.
func (v IntElement) Value() (int64, bool) { return ParseInt(v.Node.Text()) }

// SetValue replaces the content.
func (v IntElement) SetValue(i int64) error { return v.Node.SetText(formatInt(i)) }

// FloatElement is a view of an element whose content is a number.
type FloatElement struct{ Node markup.Node }

// Value returns the content and whether it is a number.
func (v FloatElement) Value() (float64, bool) { return ParseFloat(v.Node.Text()) }

// SetValue replaces the content.
func (v FloatElement) SetValue(f float64) error { return v.Node.SetText(FormatFloat(f)) }

// EnumElement is a view of an element whose content is a value of an
// enumeration.
type EnumElement[T ~string] struct{ Node markup.Node }

// Value returns the content.
func (v EnumElement[T]) Value() T { return T(v.Node.Text()) }

// SetValue replaces the content.
func (v EnumElement[T]) SetValue(s T) error { return v.Node.SetText(string(s)) }
