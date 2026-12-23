package drawing

import (
	"iter"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// The namespaces of the drawing anchors of word processing documents and
// spreadsheets.
const (
	DocumentDrawingNamespace = "http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"
	SheetDrawingNamespace    = "http://schemas.openxmlformats.org/drawingml/2006/spreadsheetDrawing"
)

// ObjectProperties are the non-visual properties of a drawing object:
// wp:docPr, or the cNvPr of a shape or picture.
type ObjectProperties struct {
	ID          int
	Name        string
	Description string // the alternative text
	Title       string
	Hidden      bool
}

// ParseObjectProperties reads a wp:docPr or cNvPr element.
func ParseObjectProperties(n markup.Node) ObjectProperties {
	return ObjectProperties{intAttr(n, "id").Value, attr(n, "name"), attr(n, "descr"), attr(n, "title"), boolAttr(n, "hidden").Value}
}

func (p ObjectProperties) attrs() []string {
	hidden := ""
	if p.Hidden {
		hidden = "1"
	}
	return []string{"id", strconv.Itoa(p.ID), "name", p.Name, "descr", p.Description, "title", p.Title, "hidden", hidden}
}

// SetObjectProperties writes p to a wp:docPr or cNvPr element.
func SetObjectProperties(n markup.Node, p ObjectProperties) error {
	if n.IsZero() {
		return errNoNode
	}
	was := ParseObjectProperties(n)
	if err := setChanged(n, was.attrs(), p.attrs()); err != nil {
		return err
	}
	// The name is required, even when empty.
	if _, ok := n.Attr("", "name"); !ok {
		return n.SetAttr("", "name", p.Name)
	}
	return nil
}

// Margins are distances at the four sides of a box.
type Margins struct{ Left, Top, Right, Bottom EMU }

// DocumentPosition is wp:positionH or wp:positionV: an alignment or an offset
// relative to a part of the page.
type DocumentPosition struct {
	RelativeFrom string // "page", "margin", "column", "paragraph", …
	Align        string // "left", "center", "top", …; "" when Offset is used
	Offset       EMU
}

// DocumentWrap says how text flows around an anchored object.
type DocumentWrap struct {
	Kind string // "none", "square", "tight", "through" or "topAndBottom"
	Text string // the sides text flows on: "bothSides", "left", "right", "largest"
	// Distances is the space kept from the text, where the wrap element gives
	// its own.
	Distances Margins
	// Polygon is the outline of a tight or through wrap, in units of 1/21600
	// of the object's size.
	Polygon []Point
}

// DocumentDrawing is wp:inline or wp:anchor, the placement of an object in a
// document.
type DocumentDrawing struct {
	Inline       bool
	Distances    Margins
	Extent       Size
	EffectExtent Margins // how far effects reach beyond the extent
	Properties   ObjectProperties
	// The rest apply to an anchor. SimplePosition is used when set.
	SimplePosition                   Opt[Point]
	RelativeHeight                   int64 // the order of overlapping objects
	BehindText, Locked, LayoutInCell bool
	AllowOverlap                     bool
	Horizontal, Vertical             DocumentPosition
	Wrap                             DocumentWrap
}

const maxWrapPoints = 10000

var wrapElements = map[string]string{"wrapNone": "none", "wrapSquare": "square", "wrapTight": "tight",
	"wrapThrough": "through", "wrapTopAndBottom": "topAndBottom"}

// child returns the child of n with a name, looking into the branch of
// mc:AlternateContent that is read, and the child of n that holds it.
func child(n markup.Node, space, local string) (found, holder markup.Node) {
	for c := range consumer.Children(n) {
		if c.Is(space, local) {
			holder = c
			for !holder.IsZero() && holder.Parent() != n {
				holder = holder.Parent()
			}
			return c, holder
		}
	}
	return markup.Node{}, markup.Node{}
}

func wp(n markup.Node, local string) markup.Node {
	c, _ := child(n, DocumentDrawingNamespace, local)
	return c
}

func margins(n markup.Node, l, t, r, b string) Margins {
	return Margins{emuAttr(n, l).Value, emuAttr(n, t).Value, emuAttr(n, r).Value, emuAttr(n, b).Value}
}

func wordPosition(n markup.Node) DocumentPosition {
	v, _ := parseEMU(wp(n, "posOffset").Text())
	return DocumentPosition{attr(n, "relativeFrom"), strings.TrimSpace(wp(n, "align").Text()), v}
}

func wordWrap(n markup.Node) (DocumentWrap, markup.Node) {
	for c := range consumer.Children(n) {
		kind, ok := wrapElements[c.LocalName()]
		if !ok || !c.Is(DocumentDrawingNamespace, c.LocalName()) {
			continue
		}
		w := DocumentWrap{Kind: kind, Text: attr(c, "wrapText"), Distances: margins(c, "distL", "distT", "distR", "distB")}
		for p := range wp(c, "wrapPolygon").Elements() {
			if len(w.Polygon) < maxWrapPoints {
				w.Polygon = append(w.Polygon, Point{emuAttr(p, "x").Value, emuAttr(p, "y").Value})
			}
		}
		return w, c
	}
	return DocumentWrap{}, markup.Node{}
}

// ParseDocumentDrawing reads wp:inline or wp:anchor; false for anything else.
func ParseDocumentDrawing(n markup.Node) (DocumentDrawing, bool) {
	inline := n.Is(DocumentDrawingNamespace, "inline")
	if !inline && !n.Is(DocumentDrawingNamespace, "anchor") {
		return DocumentDrawing{}, false
	}
	extent := wp(n, "extent")
	d := DocumentDrawing{
		Inline: inline, Distances: margins(n, "distL", "distT", "distR", "distB"),
		Extent:       Size{emuAttr(extent, "cx").Value, emuAttr(extent, "cy").Value},
		EffectExtent: margins(wp(n, "effectExtent"), "l", "t", "r", "b"),
		Properties:   ParseObjectProperties(wp(n, "docPr")),
	}
	if inline {
		return d, true
	}
	if boolAttr(n, "simplePos").Value {
		p := wp(n, "simplePos")
		d.SimplePosition = Set(Point{emuAttr(p, "x").Value, emuAttr(p, "y").Value})
	}
	v, _ := parseInt(attr(n, "relativeHeight"))
	d.RelativeHeight = v
	d.BehindText, d.Locked = boolAttr(n, "behindDoc").Value, boolAttr(n, "locked").Value
	d.LayoutInCell, d.AllowOverlap = boolAttr(n, "layoutInCell").Value, boolAttr(n, "allowOverlap").Value
	d.Horizontal, d.Vertical = wordPosition(wp(n, "positionH")), wordPosition(wp(n, "positionV"))
	d.Wrap, _ = wordWrap(n)
	return d, true
}

// Graphic returns the a:graphicData element of a wp:inline or wp:anchor, or of
// a graphic frame; its uri attribute says what it holds.
func Graphic(n markup.Node) markup.Node {
	return dml(dml(n, "graphic"), "graphicData")
}

// SetDocumentDrawing writes the size, the placement, the wrapping and the object
// properties to wp:inline or wp:anchor. Whether it is inline is not changed.
// The wrapping is rewritten only when it differs, without its effect extent.
// A position that differs replaces the alternatives that newer applications
// wrote for it.
func SetDocumentDrawing(n markup.Node, d DocumentDrawing) error {
	was, ok := ParseDocumentDrawing(n)
	if !ok {
		return errNoNode
	}
	dist := func(m Margins) []string {
		return []string{"distT", itoa(m.Top), "distB", itoa(m.Bottom), "distL", itoa(m.Left), "distR", itoa(m.Right)}
	}
	if err := setChanged(n, dist(was.Distances), dist(d.Distances)); err != nil {
		return err
	}
	if e := wp(n, "extent"); d.Extent != was.Extent {
		if e.IsZero() {
			return errNoNode
		}
		if err := setAttrs(e, "cx", itoa(d.Extent.CX), "cy", itoa(d.Extent.CY)); err != nil {
			return err
		}
	}
	if m := d.EffectExtent; m != was.EffectExtent {
		e := wp(n, "effectExtent")
		if e.IsZero() {
			return errNoNode
		}
		if err := setAttrs(e, "l", itoa(m.Left), "t", itoa(m.Top), "r", itoa(m.Right), "b", itoa(m.Bottom)); err != nil {
			return err
		}
	}
	if d.Properties != was.Properties {
		if err := SetObjectProperties(wp(n, "docPr"), d.Properties); err != nil {
			return err
		}
	}
	if was.Inline {
		return nil
	}
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	attrs := func(d DocumentDrawing) []string {
		return []string{"simplePos", flag(d.SimplePosition.Set), "relativeHeight", itoa(d.RelativeHeight),
			"behindDoc", flag(d.BehindText), "locked", flag(d.Locked), "layoutInCell", flag(d.LayoutInCell),
			"allowOverlap", flag(d.AllowOverlap)}
	}
	if err := setChanged(n, attrs(was), attrs(d)); err != nil {
		return err
	}
	if p := d.SimplePosition; p.Set && p != was.SimplePosition {
		e := wp(n, "simplePos")
		if e.IsZero() {
			return errNoNode
		}
		if err := setAttrs(e, "x", itoa(p.Value.X), "y", itoa(p.Value.Y)); err != nil {
			return err
		}
	}
	prefix := n.Prefix()
	if prefix != "" {
		prefix += ":"
	}
	for _, p := range []struct {
		name     string
		was, now DocumentPosition
	}{{"positionH", was.Horizontal, d.Horizontal}, {"positionV", was.Vertical, d.Vertical}} {
		if p.was == p.now {
			continue
		}
		_, holder := child(n, DocumentDrawingNamespace, p.name)
		if holder.IsZero() {
			return errNoNode
		}
		inner := "<" + prefix + "posOffset>" + itoa(p.now.Offset) + "</" + prefix + "posOffset>"
		if p.now.Align != "" {
			inner = "<" + prefix + "align>" + markup.Escape(p.now.Align) + "</" + prefix + "align>"
		}
		if _, err := holder.ReplaceXML("<" + prefix + p.name + ` relativeFrom="` + markup.Escape(p.now.RelativeFrom) + `">` +
			inner + "</" + prefix + p.name + ">"); err != nil {
			return err
		}
	}
	if wrapXML(prefix, was.Wrap) == wrapXML(prefix, d.Wrap) {
		return nil
	}
	_, old := wordWrap(n)
	if old.IsZero() {
		return errNoNode
	}
	_, err := old.ReplaceXML(wrapXML(prefix, d.Wrap))
	return err
}

func wrapXML(prefix string, w DocumentWrap) string {
	name := ""
	for element, kind := range wrapElements {
		if kind == w.Kind {
			name = element
		}
	}
	if name == "" {
		name = "wrapNone"
	}
	var out xw
	polygon := name == "wrapTight" || name == "wrapThrough"
	// Each wrap element takes its own attributes.
	text, vertical, sides := w.Text, false, false
	switch {
	case name == "wrapSquare":
		vertical, sides = true, true
	case polygon:
		sides = true
	case name == "wrapTopAndBottom":
		vertical, text = true, ""
	default:
		text = ""
	}
	if text == "" && sides {
		text = "bothSides"
	}
	dist := func(v EMU, allowed bool) string {
		if !allowed {
			return ""
		}
		return unless(v, 0)
	}
	out.start(prefix+name, "wrapText", text, "distT", dist(w.Distances.Top, vertical), "distB", dist(w.Distances.Bottom, vertical),
		"distL", dist(w.Distances.Left, sides), "distR", dist(w.Distances.Right, sides))
	if polygon {
		points := w.Polygon
		if len(points) < 3 {
			points = []Point{{0, 0}, {0, 21600}, {21600, 21600}, {21600, 0}, {0, 0}}
		}
		out.start(prefix+"wrapPolygon", "edited", "0")
		for i, p := range points {
			element := "lineTo"
			if i == 0 {
				element = "start"
			}
			out.leaf(prefix+element, "x", itoa(p.X), "y", itoa(p.Y))
		}
		out.end()
	}
	out.end()
	s := out.String()
	if prefix == "" {
		// xw gives unprefixed names the DrawingML prefix.
		s = strings.ReplaceAll(strings.ReplaceAll(s, "<a:", "<"), "</a:", "</")
	}
	return s
}

// CellMarker is a point of a sheet: a cell, counted from 0, and an offset into
// it.
type CellMarker struct {
	Column, Row             int
	ColumnOffset, RowOffset EMU
}

// AnchorKind says what a spreadsheet anchor holds on to.
type AnchorKind uint8

// The kinds: xdr:twoCellAnchor, xdr:oneCellAnchor and xdr:absoluteAnchor.
const (
	TwoCellAnchor AnchorKind = iota + 1
	OneCellAnchor
	AbsoluteAnchor
)

// SheetAnchor places an object on a sheet.
type SheetAnchor struct {
	Kind     AnchorKind
	EditAs   string     // two cells: "twoCell" (the default), "oneCell" or "absolute"
	From, To CellMarker // From for one and two cells, To for two
	Position Point      // absolute
	Extent   Size       // one cell and absolute
	// Whether the object is locked and printed with the sheet; both default to
	// true.
	LocksWithSheet, PrintsWithSheet bool
}

var anchorKinds = map[string]AnchorKind{"twoCellAnchor": TwoCellAnchor, "oneCellAnchor": OneCellAnchor,
	"absoluteAnchor": AbsoluteAnchor}

func xdr(n markup.Node, local string) markup.Node {
	c, _ := child(n, SheetDrawingNamespace, local)
	return c
}

func cellMarker(n markup.Node) CellMarker {
	text := func(name string) string { return strings.TrimSpace(xdr(n, name).Text()) }
	col, _ := parseInt32[int](text("col"))
	row, _ := parseInt32[int](text("row"))
	colOff, _ := parseEMU(text("colOff"))
	rowOff, _ := parseEMU(text("rowOff"))
	return CellMarker{col, row, colOff, rowOff}
}

// officeConsumer reads Markup Compatibility as an application that knows the
// namespaces of the standard and of Office's extensions to it.
var officeConsumer = markup.Consumer{Understands: func(ns string) bool {
	return strings.HasPrefix(ns, "http://schemas.openxmlformats.org/") ||
		strings.HasPrefix(ns, "http://schemas.microsoft.com/office/")
}}

// SheetAnchors returns the anchors of a spreadsheet drawing, given its root
// element (xdr:wsDr), in the order they are written, which is the order they
// are painted in. An anchor inside mc:AlternateContent is read by the rules of
// ECMA-376 Part 3: it is that of the first mc:Choice whose namespaces are all
// among those of the standard and of Office's extensions, else that of
// mc:Fallback; with neither there is none. The tree is not changed. An element
// of the drawing namespace that is no anchor is not returned.
func SheetAnchors(root markup.Node) iter.Seq[markup.Node] {
	return func(yield func(markup.Node) bool) {
		for n := range officeConsumer.Children(root) {
			if anchorKinds[n.LocalName()] != 0 && n.Is(SheetDrawingNamespace, n.LocalName()) && !yield(n) {
				return
			}
		}
	}
}

// ParseSheetAnchor reads an anchor of a spreadsheet drawing; false for
// anything else.
func ParseSheetAnchor(n markup.Node) (SheetAnchor, bool) {
	kind := anchorKinds[n.LocalName()]
	if kind == 0 || !n.Is(SheetDrawingNamespace, n.LocalName()) {
		return SheetAnchor{}, false
	}
	data := xdr(n, "clientData")
	a := SheetAnchor{Kind: kind, LocksWithSheet: boolAttr(data, "fLocksWithSheet").Or(true),
		PrintsWithSheet: boolAttr(data, "fPrintsWithSheet").Or(true)}
	if kind != AbsoluteAnchor {
		a.From = cellMarker(xdr(n, "from"))
	}
	if kind == TwoCellAnchor {
		a.To = cellMarker(xdr(n, "to"))
		a.EditAs = str(n, "editAs").Or("twoCell")
		return a, true
	}
	if kind == AbsoluteAnchor {
		p := xdr(n, "pos")
		a.Position = Point{emuAttr(p, "x").Value, emuAttr(p, "y").Value}
	}
	e := xdr(n, "ext")
	a.Extent = Size{emuAttr(e, "cx").Value, emuAttr(e, "cy").Value}
	return a, true
}

// SheetObject returns the object an anchor places: xdr:sp, xdr:pic,
// xdr:graphicFrame, xdr:grpSp, xdr:cxnSp or xdr:contentPart, or the zero node.
func SheetObject(anchor markup.Node) markup.Node {
	for c := range consumer.Children(anchor) {
		switch c.LocalName() {
		case "sp", "pic", "graphicFrame", "grpSp", "cxnSp", "contentPart":
			return c
		}
	}
	return markup.Node{}
}

// SetSheetAnchor writes a to an anchor element of the same kind.
func SetSheetAnchor(n markup.Node, a SheetAnchor) error {
	was, ok := ParseSheetAnchor(n)
	if !ok || was.Kind != a.Kind {
		return errNoNode
	}
	marker := func(name string, was, now CellMarker) error {
		if was == now {
			return nil
		}
		m := xdr(n, name)
		for _, v := range [][2]string{{"col", strconv.Itoa(now.Column)}, {"colOff", itoa(now.ColumnOffset)},
			{"row", strconv.Itoa(now.Row)}, {"rowOff", itoa(now.RowOffset)}} {
			e := xdr(m, v[0])
			if e.IsZero() {
				return errNoNode
			}
			if e.Text() != v[1] {
				if err := e.SetText(v[1]); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if a.Kind != AbsoluteAnchor {
		if err := marker("from", was.From, a.From); err != nil {
			return err
		}
	}
	pair := func(name string, changed bool, first, x, second, y string) error {
		if !changed {
			return nil
		}
		e := xdr(n, name)
		if e.IsZero() {
			return errNoNode
		}
		return setAttrs(e, first, x, second, y)
	}
	switch a.Kind {
	case TwoCellAnchor:
		if err := marker("to", was.To, a.To); err != nil {
			return err
		}
		if a.EditAs != was.EditAs {
			if err := setAttr(n, "editAs", a.EditAs); err != nil {
				return err
			}
		}
	case AbsoluteAnchor:
		if err := pair("pos", a.Position != was.Position, "x", itoa(a.Position.X), "y", itoa(a.Position.Y)); err != nil {
			return err
		}
		fallthrough
	default:
		if err := pair("ext", a.Extent != was.Extent, "cx", itoa(a.Extent.CX), "cy", itoa(a.Extent.CY)); err != nil {
			return err
		}
	}
	flag := func(b bool) string {
		if b {
			return ""
		}
		return "0"
	}
	return pair("clientData", a.LocksWithSheet != was.LocksWithSheet || a.PrintsWithSheet != was.PrintsWithSheet,
		"fLocksWithSheet", flag(a.LocksWithSheet), "fPrintsWithSheet", flag(a.PrintsWithSheet))
}
