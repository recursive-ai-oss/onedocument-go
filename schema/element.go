package schema

import (
	"strconv"

	"recursiveai.org/go/onedocument/markup"
)

// StringElement is a view of an element whose content is a string.
type StringElement struct{ Node markup.Node }

// Value returns the content.
func (v StringElement) Value() string { return v.Node.Text() }

// SetValue replaces the content.
func (v StringElement) SetValue(s string) error { return SetText(v.Node, s) }

// Lang returns the xml:lang attribute, the language of the content.
func (v StringElement) Lang() (string, bool) { return v.Node.Attr(markup.XMLNamespace, "lang") }

// SetLang sets the xml:lang attribute.
func (v StringElement) SetLang(tag string) error {
	return SetAttr(v.Node, markup.XMLNamespace, "lang", tag)
}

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

// UintElement is a view of an element whose content is an unsigned integer.
type UintElement struct{ Node markup.Node }

// Value returns the content and whether it is an unsigned integer.
func (v UintElement) Value() (uint64, bool) { return ParseUint(v.Node.Text()) }

// SetValue replaces the content.
func (v UintElement) SetValue(u uint64) error { return v.Node.SetText(strconv.FormatUint(u, 10)) }

// MeasureElement is a view of an element whose content is a measure in the
// unit T.
type MeasureElement[T Unit] struct{ Node markup.Node }

// Value returns the content in the unit T and whether it is a measure.
func (v MeasureElement[T]) Value() (T, bool) { return ParseMeasure[T](v.Node.Text()) }

// SetValue replaces the content, writing the number.
func (v MeasureElement[T]) SetValue(x T) error {
	return v.Node.SetText(strconv.FormatInt(int64(x), 10))
}

// PercentElement is a view of an element whose content is a percentage.
type PercentElement struct{ Node markup.Node }

// Value returns the content and whether it is a percentage.
func (v PercentElement) Value() (Percent, bool) { return ParsePercent(v.Node.Text()) }

// SetValue replaces the content, with a percent sign in a Strict document.
func (v PercentElement) SetValue(x Percent) error { return v.Node.SetText(FormatPercent(v.Node, x)) }
