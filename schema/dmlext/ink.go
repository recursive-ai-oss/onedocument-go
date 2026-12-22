package dmlext

import (
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/schema"
)

// InkBrushProperty is a view of an InkML brushProperty element, which carries
// Office's ink effects: the names inkEffects, anchorX, anchorY and scaleFactor
// ([MS-ODRAWXML], the ink schema) beside those of InkML.
type InkBrushProperty struct{ Node markup.Node }

// Name returns the name attribute.
func (v InkBrushProperty) Name() (string, bool) { return v.Node.Attr("", "name") }

// SetName sets the name attribute.
func (v InkBrushProperty) SetName(x string) error { return schema.SetAttr(v.Node, "", "name", x) }

// Value returns the value attribute.
func (v InkBrushProperty) Value() (string, bool) { return v.Node.Attr("", "value") }

// SetValue sets the value attribute.
func (v InkBrushProperty) SetValue(x string) error { return schema.SetAttr(v.Node, "", "value", x) }
