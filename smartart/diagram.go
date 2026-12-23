package smartart

import (
	"errors"
	"strconv"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsDGM = "http://schemas.openxmlformats.org/drawingml/2006/diagram"
	nsDSP = "http://schemas.microsoft.com/office/drawing/2008/diagram"
	nsA   = "http://schemas.openxmlformats.org/drawingml/2006/main"
	nsR   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

	relDrawing  = "http://schemas.microsoft.com/office/2007/relationships/diagramDrawing"
	typeDrawing = "application/vnd.ms-office.drawingml.diagramDrawing+xml"
)

// Limits of one diagram. Larger ones are refused with [diag.ErrLimit].
const (
	maxPoints = 20_000
	maxItems  = 5_000
	maxDepth  = 64
	maxSteps  = 2_000_000
	// maxText bounds the characters shaped while fitting text.
	maxText = 4_000_000
)

func limitError(msg string) error {
	return diag.NewError(diag.ErrLimit, "smartart.limit", diag.Location{}, msg)
}

func formatError(msg string) error {
	return diag.NewError(diag.ErrFormat, "smartart.format", diag.Location{}, msg)
}

// Parts are the parts of one diagram. Data is required. Without Layout the
// diagram cannot be laid out; without Style or Colors shapes have no styling;
// without Drawing nothing is stored.
type Parts struct {
	Data, Layout, Style, Colors, Drawing []byte
}

// Diagram is one SmartArt diagram. It is safe for concurrent reads, not for
// concurrent edits.
type Diagram struct {
	data  *model
	parts Parts

	// Set when the diagram belongs to a package.
	frame *Frame
	// dirty is set by the first edit, which also drops the drawing.
	dirty bool
}

// New reads a diagram from the bytes of its parts. Only the data model is
// parsed now; the others are parsed when they are used. The result belongs to
// no package: edits are read back with [Diagram.Data].
func New(p Parts) (*Diagram, error) {
	doc, err := markup.Parse(p.Data)
	if err != nil {
		return nil, err
	}
	m, err := readModel(doc)
	if err != nil {
		return nil, err
	}
	return &Diagram{data: m, parts: p}, nil
}

// Data returns the data model part as it now is.
func (d *Diagram) Data() []byte { return d.data.doc.Bytes() }

// Frame is a place in a package that shows a diagram.
type Frame struct {
	// Host is the name of the part that holds the frame: a slide, a document
	// story or a worksheet drawing.
	Host string
	// The names of the parts the frame points at, "" when a relationship is
	// missing.
	DataPart, LayoutPart, StylePart, ColorsPart string
	// Width and Height are the size of the frame in EMUs, zero when the file
	// does not state one.
	Width, Height drawing.EMU

	pkg *opc.Package
}

// Find returns the diagram frames of a package, in the order of its parts and
// then of the frames in each.
func Find(pkg *opc.Package) ([]*Frame, error) {
	if pkg == nil {
		return nil, errors.New("smartart: nil package")
	}
	var out []*Frame
	for part := range pkg.Parts() {
		rels, err := part.Relationships()
		if err != nil || rels.Len() == 0 {
			continue
		}
		has := false
		for r := range rels.All() {
			if isRel(r.Type, "diagramData") {
				has = true
			}
		}
		if !has {
			continue
		}
		data, err := part.Data()
		if err != nil {
			return nil, err
		}
		doc, err := markup.Parse(data, markup.WithPart(part.Name()))
		if err != nil {
			return nil, err
		}
		for n := range doc.Root().Descendants() {
			if n.LocalName() != "relIds" || markup.Canonical(n.NamespaceURI()) != nsDGM {
				continue
			}
			if len(out) >= maxItems {
				return nil, limitError("too many diagram frames")
			}
			f := &Frame{Host: part.Name(), pkg: pkg}
			f.DataPart = target(rels, attrNS(n, nsR, "dm"))
			f.LayoutPart = target(rels, attrNS(n, nsR, "lo"))
			f.StylePart = target(rels, attrNS(n, nsR, "qs"))
			f.ColorsPart = target(rels, attrNS(n, nsR, "cs"))
			f.Width, f.Height = frameSize(n)
			out = append(out, f)
		}
	}
	return out, nil
}

// FrameOf returns the frame whose dgm:relIds is under node, which is part of
// host, or false when there is none. It serves callers that walk the content
// of a part themselves.
func FrameOf(pkg *opc.Package, host *opc.Part, node markup.Node) (*Frame, bool) {
	if pkg == nil || host == nil || node.IsZero() {
		return nil, false
	}
	rels, err := host.Relationships()
	if err != nil {
		return nil, false
	}
	for n := range node.Descendants() {
		if n.LocalName() == "relIds" && markup.Canonical(n.NamespaceURI()) == nsDGM {
			f := &Frame{Host: host.Name(), pkg: pkg,
				DataPart: target(rels, attrNS(n, nsR, "dm")), LayoutPart: target(rels, attrNS(n, nsR, "lo")),
				StylePart: target(rels, attrNS(n, nsR, "qs")), ColorsPart: target(rels, attrNS(n, nsR, "cs"))}
			f.Width, f.Height = frameSize(n)
			return f, true
		}
	}
	return nil, false
}

func isRel(typ, name string) bool {
	return markup.Canonical(typ) == nsR+"/"+name || typ == nsR+"/"+name
}

func attrNS(n markup.Node, space, local string) string {
	if v, ok := n.Attr(space, local); ok {
		return v
	}
	for a := range n.Attrs() {
		if a.Name.Local == local && markup.Canonical(a.Name.Space) == space {
			return a.Value
		}
	}
	return ""
}

func target(rels *opc.Relationships, id string) string {
	r, ok := rels.ByID(id)
	if !ok || r.External {
		return ""
	}
	p := rels.Part(r)
	if p == nil {
		return ""
	}
	return p.Name()
}

// frameSize finds the size stated around a dgm:relIds: the transform of a
// graphic frame, or the extent of a Word drawing or sheet anchor.
func frameSize(n markup.Node) (drawing.EMU, drawing.EMU) {
	size := func(ext markup.Node) (int64, int64, bool) {
		if ext.IsZero() {
			return 0, 0, false
		}
		x, _ := ext.Attr("", "cx")
		y, _ := ext.Attr("", "cy")
		cx, err1 := strconv.ParseInt(x, 10, 64)
		cy, err2 := strconv.ParseInt(y, 10, 64)
		const most = 1 << 40
		if err1 != nil || err2 != nil || cx <= 0 || cy <= 0 || cx > most || cy > most {
			return 0, 0, false
		}
		return cx, cy, true
	}
	for p, depth := n.Parent(), 0; !p.IsZero() && depth < 16; p, depth = p.Parent(), depth+1 {
		for c := range p.Elements() {
			switch c.LocalName() {
			case "xfrm":
				for e := range c.Elements() {
					if e.LocalName() == "ext" {
						if cx, cy, ok := size(e); ok {
							return drawing.EMU(cx), drawing.EMU(cy)
						}
					}
				}
			case "extent", "ext":
				if cx, cy, ok := size(c); ok {
					return drawing.EMU(cx), drawing.EMU(cy)
				}
			}
		}
	}
	return 0, 0
}

// Diagram reads the diagram the frame shows. Edits to it change the package.
func (f *Frame) Diagram() (*Diagram, error) {
	read := func(name string) ([]byte, error) {
		if name == "" || f.pkg == nil {
			return nil, nil
		}
		p := f.pkg.Part(name)
		if p == nil {
			return nil, nil
		}
		return p.Data()
	}
	var p Parts
	var err error
	if p.Data, err = read(f.DataPart); err != nil {
		return nil, err
	}
	if p.Data == nil {
		return nil, formatError("the diagram has no data model")
	}
	if p.Layout, err = read(f.LayoutPart); err != nil {
		return nil, err
	}
	if p.Style, err = read(f.StylePart); err != nil {
		return nil, err
	}
	if p.Colors, err = read(f.ColorsPart); err != nil {
		return nil, err
	}
	d, err := New(p)
	if err != nil {
		return nil, err
	}
	d.frame = f
	if name := f.drawingPart(d.data.drawingRel()); name != "" {
		if d.parts.Drawing, err = read(name); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// drawingPart is the part the data model's drawing relationship names, which
// is a relationship of the host.
func (f *Frame) drawingPart(id string) string {
	if id == "" || f.pkg == nil {
		return ""
	}
	host := f.pkg.Part(f.Host)
	if host == nil {
		return ""
	}
	rels, err := host.Relationships()
	if err != nil {
		return ""
	}
	if r, ok := rels.ByID(id); !ok || r.Type != relDrawing {
		return ""
	}
	return target(rels, id)
}
