package officeart

import (
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/internal/officeart"
)

// Rect is a rectangle of a group's coordinate space.
type Rect struct{ Left, Top, Right, Bottom int32 }

// Shape is a shape of a drawing (2.2.14).
type Shape struct {
	ID    uint32
	Type  int // MSOSPT
	Flags uint32
	// GroupSpace is the coordinate space a group gives its children.
	GroupSpace *Rect
	// ChildAnchor is where the shape is in the space of its group.
	ChildAnchor *Rect
	// The data of the host format's records; nil when the shape has none.
	ClientAnchor, ClientData, ClientTextbox []byte
	Properties                              Properties
	// Children are the shapes of a group.
	Children []*Shape
}

// Drawing is one drawing: of a slide, a sheet or a document (2.2.13).
type Drawing struct {
	ID int
	// Root is the group that holds every shape, or nil.
	Root *Shape
	// Background is the shape of the background, or nil.
	Background *Shape
}

func rect(b []byte) *Rect {
	if len(b) < 16 {
		return nil
	}
	i := func(at int) int32 { return int32(le.Uint32(b[at:])) }
	return &Rect{i(0), i(4), i(8), i(12)}
}

func (rd *reader) shape(container Record) *Shape {
	s := &Shape{}
	props := map[uint16]Property{}
	host := func(b []byte) []byte {
		if b == nil {
			return []byte{}
		}
		return b
	}
	for _, r := range container.Children {
		switch {
		case r.Type == officeart.FSPGR:
			s.GroupSpace = rect(r.Data)
		case r.Type == officeart.FSP && len(r.Data) >= 8:
			s.ID, s.Flags, s.Type = le.Uint32(r.Data), le.Uint32(r.Data[4:]), r.Instance
		case r.Type == officeart.ChildAnchor:
			s.ChildAnchor = rect(r.Data)
		case r.Type == officeart.ClientAnchor:
			s.ClientAnchor = host(r.Data)
		case r.Type == officeart.ClientData:
			s.ClientData = host(r.Data)
		case r.Type == officeart.ClientTextbox:
			s.ClientTextbox = host(r.Data)
		case isTable(r.Type):
			rd.table(props, r)
		}
	}
	s.Properties = sorted(props)
	return s
}

// group returns the group a container holds: its first shape, with the others
// as children. Depth is bounded by the parsing of the records.
func (rd *reader) group(container Record) *Shape {
	var head *Shape
	for _, r := range container.Children {
		var s *Shape
		switch r.Type {
		case officeart.SpContainer:
			s = rd.shape(r)
		case officeart.SpgrContainer:
			s = rd.group(r)
		}
		switch {
		case s == nil:
		case head == nil:
			head = s
		default:
			head.Children = append(head.Children, s)
		}
	}
	return head
}

// ReadDrawing reads a drawing container.
func ReadDrawing(data []byte, opts ...Option) (*Drawing, []diag.Defect, error) {
	rd := newReader(opts)
	c, err := rd.container(data, officeart.DgContainer, "drawing container")
	if err != nil {
		return nil, rd.defects, err
	}
	d := &Drawing{}
	for _, r := range c.Children {
		switch r.Type {
		case fdg:
			d.ID = r.Instance
		case officeart.SpgrContainer:
			d.Root = rd.group(r)
		case officeart.SpContainer:
			d.Background = rd.shape(r)
		}
	}
	return d, rd.defects, nil
}

// The records of a drawing (FDG) and of the drawing group (FDGG).
const (
	fdgg = 0xF006
	fdg  = 0xF008
)
