package presentation

import (
	"iter"
	"strconv"
	"sync/atomic"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Surface is a part that holds shapes: a [Slide], [Layout], [Master] or
// [Notes] page, the notes master or the handout master.
type Surface interface {
	// Part returns the part the surface is stored in.
	Part() *opc.Part
	// Node returns the root element of the part, the zero Node if the part
	// cannot be read.
	Node() markup.Node
	// Load reads the part if it has not been read and returns what stops it
	// from being used.
	Load() error
	// Name returns the name of the common slide data, p:cSld.
	Name() string
	// Shapes iterates over the top-level shapes, back to front.
	Shapes() iter.Seq[*Shape]
	// ColorMap returns the colour mapping in effect: the theme colour that
	// each of the mapped colours stands for (ECMA-376 Part 1, 19.3.1.6).
	ColorMap() drawing.ColorMap
	// Resolve reads what the surface inherits, to say what its shapes, text
	// and background look like.
	Resolve() *Resolution

	base() *surface
}

type surfaceKind uint8

const (
	slideSurface surfaceKind = iota
	layoutSurface
	masterSurface
	notesSurface
	notesMasterSurface
	handoutMasterSurface
)

var rootNames = [...]string{"sld", "sldLayout", "sldMaster", "notes", "notesMaster", "handoutMaster"}

// surface is what every part with a shape tree shares.
type surface struct {
	p    *Presentation
	part *opc.Part
	kind surfaceKind
	self Surface
	held atomic.Pointer[holderSet] // see holders
}

// surface returns the object for a part, one for each part.
func (p *Presentation) surface(part *opc.Part, kind surfaceKind) Surface {
	p.mu.Lock()
	defer p.mu.Unlock()
	if s := p.surfaces[part]; s != nil {
		if s.kind != kind {
			return nil
		}
		return s.self
	}
	s := &surface{p: p, part: part, kind: kind}
	switch kind {
	case slideSurface:
		s.self = &Slide{surface: s}
	case layoutSurface:
		s.self = &Layout{s}
	case masterSurface:
		s.self = &Master{s}
	case notesSurface:
		s.self = &Notes{s}
	case notesMasterSurface:
		s.self = &NotesMaster{s}
	default:
		s.self = &HandoutMaster{s}
	}
	p.surfaces[part] = s
	return s.self
}

func (s *surface) base() *surface { return s }

// Part returns the part the surface is stored in.
func (s *surface) Part() *opc.Part { return s.part }

// Node returns the root element of the part, the zero Node if the part cannot
// be read; [Presentation.Defects] then says why.
func (s *surface) Node() markup.Node {
	n, _ := s.p.root(s.part, nsP, rootNames[s.kind])
	return n
}

// Load reads the part if it has not been read and returns what stops it from
// being used, such as a limit or damaged markup. The other methods treat such a
// part as empty.
func (s *surface) Load() error {
	_, err := s.p.root(s.part, nsP, rootNames[s.kind])
	return err
}

// Name returns the name of the common slide data, p:cSld, which for a layout is
// the name PowerPoint shows.
func (s *surface) Name() string {
	return attr(s.Node().Child(nsP, "cSld"), "name")
}

// related returns the target of the first relationship of a type, or nil.
func (p *Presentation) related(part *opc.Part, typ string) *opc.Part {
	if part == nil {
		return nil
	}
	rels, err := part.Relationships()
	if err != nil {
		p.report("pptx.part-unreadable", diag.Dropped, diag.Location{Part: part.Name()}, "the relationships cannot be read: "+err.Error())
		return nil
	}
	for rel := range rels.ByType(typ) {
		if t := rels.Part(rel); t != nil {
			return t
		}
	}
	return nil
}

// byID returns the target of the relationship an r:id attribute names, or nil.
func (p *Presentation) byID(part *opc.Part, id string) *opc.Part {
	if part == nil || id == "" {
		return nil
	}
	rels, err := part.Relationships()
	if err != nil {
		return nil
	}
	rel, ok := rels.ByID(id)
	if !ok {
		return nil
	}
	return rels.Part(rel)
}

func attr(n markup.Node, local string) string {
	v, _ := n.Attr("", local)
	return v
}

func relID(n markup.Node) string {
	v, _ := n.Attr(nsR, "id")
	return v
}

func intAttr(n markup.Node, local string, def int64) int64 {
	if v, ok := n.Attr("", local); ok {
		if i, err := strconv.ParseInt(v, 10, 64); err == nil {
			return i
		}
	}
	return def
}

// boolAttr reads an xsd:boolean.
func boolAttr(n markup.Node, local string, def bool) bool {
	switch v, _ := n.Attr("", local); v {
	case "1", "true", "on":
		return true
	case "0", "false", "off":
		return false
	}
	return def
}
