package drawing

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// FillOverlay blends a second fill over a shape or picture.
type FillOverlay struct {
	Blend string // "over", "mult", "screen", "darken" or "lighten"
	Fill  Fill
}

// EffectNode is one element of an effect graph, a:effectDag: an effect, a
// container of effects (a:cont), or a part of one. The elements of such a graph
// are kept as they are written, in order.
type EffectNode struct {
	Name     string // the element name, such as "cont", "blend" or "outerShdw"
	Attrs    []EffectAttr
	Color    Color // set when the element is a colour
	Children []EffectNode
}

// EffectAttr is an attribute of an [EffectNode]; a relationship attribute has
// the prefix "r:".
type EffectAttr struct{ Name, Value string }

// Attr returns the value of an attribute, or "".
func (e EffectNode) Attr(name string) string {
	for _, a := range e.Attrs {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

// Effect graphs deeper or larger than this are cut off.
const (
	maxEffectDepth = 32
	maxEffectNodes = 4096
)

func effectNode(n markup.Node, depth int, count *int) EffectNode {
	e := EffectNode{Name: dmlName(n)}
	for a := range n.Attrs() {
		switch a.Name.Space {
		case "":
			e.Attrs = append(e.Attrs, EffectAttr{a.Name.Local, a.Value})
		case RelationshipsNamespace:
			e.Attrs = append(e.Attrs, EffectAttr{"r:" + a.Name.Local, a.Value})
		}
	}
	if c := ParseColor(n); c.IsSet() {
		return EffectNode{Name: e.Name, Color: c}
	}
	for child := range consumer.Children(n) {
		if dmlName(child) == "" || depth >= maxEffectDepth || *count >= maxEffectNodes {
			continue
		}
		*count++
		e.Children = append(e.Children, effectNode(child, depth+1, count))
	}
	return e
}

func (w *xw) effectNode(e EffectNode) {
	if e.Color.IsSet() {
		e.Color.write(w)
		return
	}
	w.start(e.Name)
	for _, a := range e.Attrs {
		if !strings.ContainsAny(a.Name, " <>=\"'/") {
			w.attr(a.Name, a.Value)
		}
	}
	for _, c := range e.Children {
		w.effectNode(c)
	}
	w.end()
}

func (e EffectNode) resolve(ctx ColorContext) EffectNode {
	e.Color = e.Color.Absolute(ctx)
	e.Children = slices.Clone(e.Children)
	for i := range e.Children {
		e.Children[i] = e.Children[i].resolve(ctx)
	}
	return e
}
