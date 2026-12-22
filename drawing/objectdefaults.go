package drawing

import "recursiveai.org/go/onedocument/markup"

// ObjectKind is a kind of object that a theme gives default formatting.
type ObjectKind uint8

// The kinds: a:spDef, a:lnDef and a:txDef.
const (
	ShapeDefault ObjectKind = iota
	LineDefault
	TextBoxDefault
)

var objectDefaultNames = slots{"spDef", "lnDef", "txDef"}

// ObjectDefault is a view of the formatting that a new object of one kind
// takes from the theme.
type ObjectDefault struct {
	Properties ShapeProperties // a:spPr
	// Body, ListStyle and Style are a:bodyPr, a:lstStyle and a:style, read
	// with [ParseBodyProperties], [ParseListStyle] and [ParseShapeStyle]. Style
	// is the zero node when there is none.
	Body, ListStyle, Style markup.Node
}

func objectDefault(n markup.Node) ObjectDefault {
	return ObjectDefault{ShapeProperties{dml(n, "spPr")}, dml(n, "bodyPr"), dml(n, "lstStyle"), dml(n, "style")}
}

// objectDefaults returns a:objectDefaults, or the zero node. A theme override
// has none.
func (t *Theme) objectDefaults() markup.Node {
	root := t.elements.Parent()
	if dmlName(root) != "theme" {
		return markup.Node{}
	}
	return dml(root, "objectDefaults")
}

// ObjectDefault returns the defaults of a kind of object; false when the theme
// gives none.
func (t *Theme) ObjectDefault(kind ObjectKind) (ObjectDefault, bool) {
	if int(kind) >= len(objectDefaultNames) {
		return ObjectDefault{}, false
	}
	n := dml(t.objectDefaults(), objectDefaultNames[kind])
	return objectDefault(n), !n.IsZero()
}

var themeRootSlots = slots{"themeElements", "objectDefaults", "extraClrSchemeLst", "custClrLst"}

// AddObjectDefault returns the defaults of a kind of object, creating empty
// ones when the theme gives none.
func (t *Theme) AddObjectDefault(kind ObjectKind) (ObjectDefault, error) {
	root := t.elements.Parent()
	if dmlName(root) != "theme" || int(kind) >= len(objectDefaultNames) {
		return ObjectDefault{}, errNoNode
	}
	all, err := themeRootSlots.ensure(root, 1, "objectDefaults")
	if err != nil {
		return ObjectDefault{}, err
	}
	name := objectDefaultNames[kind]
	if n := dml(all, name); !n.IsZero() {
		return objectDefault(n), nil
	}
	if err := objectDefaultNames.replace(all, int(kind), "<a:"+name+"><a:spPr/><a:bodyPr/><a:lstStyle/></a:"+name+">"); err != nil {
		return ObjectDefault{}, err
	}
	return objectDefault(dml(all, name)), nil
}
