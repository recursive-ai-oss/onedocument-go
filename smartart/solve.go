package smartart

import (
	"math"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/drawing"
)

// Geometry is in points. Products are wrapped in float64 wherever they are
// added to, so that no platform fuses them and every one gets the same
// numbers.

type rect struct{ x, y, w, h float64 }

func (r rect) cx() float64 { return r.x + float64(r.w/2) }
func (r rect) cy() float64 { return r.y + float64(r.h/2) }

// The dimension a value was taken from, when it came from a sibling: such a
// value shrinks with that dimension.
const (
	tiedW = 1
	tiedH = 2
)

type value struct {
	v    float64
	tied uint8
}

type layoutState struct {
	props map[string]value
	// Margins and padding given as a share of the font size or of the distance
	// a connector spans.
	shares map[string]float64
	box    rect
	placed bool
	rot    float64 // degrees
	adjust []drawing.Guide
	path   [][2]float64 // of a bent connector, in frame coordinates
	// arrows at the two ends of a line.
	head, tail bool
	geometry   string // of a connector
	// ring is the circle a curved connector of a cycle runs along.
	ring *ring

	fontMin   float64
	fontGroup *constraint
	// A node whose rule bounds secFontSz takes its text size from that.
	secondGroup *constraint
	secondary   bool
	fontBounds  []fontBound
}

type ring struct{ x, y, radius float64 }

// fontBound keeps the font of one node at most a share of another's.
type fontBound struct {
	of   *item
	fact float64
}

func (it *item) set(name string, v float64, tied uint8) {
	if !(v > -1e9 && v < 1e9) {
		return
	}
	if it.props == nil {
		it.props = map[string]value{}
	}
	it.props[name] = value{v, tied}
}

func (it *item) prop(name string) (float64, bool) {
	v, ok := it.props[name]
	return v.v, ok
}

// inherited is a property of the node or of the nearest ancestor that has it.
func (it *item) inherited(name string) (float64, bool) {
	for ; it != nil; it = it.parent {
		if v, ok := it.prop(name); ok {
			return v, true
		}
	}
	return 0, false
}

func (it *item) width() float64 {
	if it.placed {
		return it.box.w
	}
	if v, ok := it.prop("w"); ok {
		return v
	}
	if v, ok := it.prop("diam"); ok {
		return v
	}
	if it.parent != nil {
		return it.parent.width()
	}
	return 0
}

func (it *item) height() float64 {
	if it.placed {
		return it.box.h
	}
	if v, ok := it.prop("h"); ok {
		return v
	}
	if v, ok := it.prop("diam"); ok {
		return v
	}
	if it.parent != nil {
		return it.parent.height()
	}
	return 0
}

// edges derives the near edge and the size of a node along one axis from the
// constraints that are set (l, r, ctrX and w, or their vertical forms).
// add is what the size is changed by before the near edge is found from it.
func (it *item) edges(near, far, centre, size string, whole, add float64) (float64, float64) {
	n, hasNear := it.prop(near)
	f, hasFar := it.prop(far)
	c, hasCentre := it.prop(centre)
	s, hasSize := it.prop(size)
	if !hasSize {
		s, hasSize = it.prop("diam")
	}
	if !hasSize {
		switch {
		case hasNear && hasFar:
			s = f - n
		case hasNear && hasCentre:
			s = 2 * (c - n)
		case hasCentre && hasFar:
			s = 2 * (f - c)
		default:
			s = whole
		}
	}
	s += add
	switch {
	case hasNear:
	case hasCentre:
		n = c - float64(s/2)
	case hasFar:
		n = f - s
	default:
		n = 0
	}
	return n, max(0, s)
}

// offset is a property that is zero unless a constraint sets it.
func (it *item) offset(name string) float64 {
	v, _ := it.prop(name)
	return v
}

// between reports that two of the positions along an axis are set, which
// give the size.
func (it *item) between(near, far, centre string) bool {
	n := 0
	for _, name := range [3]string{near, far, centre} {
		if _, ok := it.prop(name); ok {
			n++
		}
	}
	return n > 1
}

func (it *item) lookup(name string) float64 {
	if it.placed {
		// A placed node is its box; offsets are within its parent.
		var px, py float64
		if it.parent != nil {
			px, py = it.parent.box.x, it.parent.box.y
		}
		switch name {
		case "w":
			return it.box.w
		case "h":
			return it.box.h
		case "l":
			return it.box.x - px
		case "t":
			return it.box.y - py
		case "r":
			return it.box.x + it.box.w - px
		case "b":
			return it.box.y + it.box.h - py
		}
	}
	if v, ok := it.prop(name); ok {
		return v
	}
	var w, h float64
	if it.parent != nil {
		w, h = it.parent.width(), it.parent.height()
	}
	switch name {
	case "w":
		if it.between("l", "r", "ctrX") {
			_, s := it.edges("l", "r", "ctrX", "w", w, it.offset("wOff"))
			return s
		}
		return it.width()
	case "h":
		if it.between("t", "b", "ctrY") {
			_, s := it.edges("t", "b", "ctrY", "h", h, it.offset("hOff"))
			return s
		}
		return it.height()
	case "l", "r", "ctrX":
		n, s := it.edges("l", "r", "ctrX", "w", w, it.offset("wOff"))
		switch name {
		case "r":
			return n + s
		case "ctrX":
			return n + float64(s/2)
		}
		return n
	case "t", "b", "ctrY":
		n, s := it.edges("t", "b", "ctrY", "h", h, it.offset("hOff"))
		switch name {
		case "b":
			return n + s
		case "ctrY":
			return n + float64(s/2)
		}
		return n
	case "diam":
		return it.width()
	case "primFontSz":
		return defaultFontSize
	}
	return 0
}

// presents reports a node made for, or showing, a point of a type.
func (it *item) presents(typ string) bool {
	// PowerPoint does not apply a constraint for a point type to a step of a
	// hierarchy that presents no point.
	if matches(it.ptype(), typ) && (it.selects || !hierarchical(it.alg)) {
		return true
	}
	return slices.ContainsFunc(it.of, func(p *dnode) bool { return matches(p.typ, typ) })
}

// chosen are the nodes a constraint or rule names: the node itself, its
// children or its descendants, by layout node name and point type (21.4.2.8).
func (x *expander) chosen(it *item, s selector) ([]*item, error) {
	var out []*item
	match := func(k *item) bool {
		return (s.forName == "" || k.name == s.forName) && (s.ptType == "" || k.presents(s.ptType))
	}
	switch s.for_ {
	case "ch":
		for _, k := range it.kids {
			if match(k) {
				out = append(out, k)
			}
		}
		return out, x.spend(len(it.kids))
	case "des":
		var walk func(*item) int
		walk = func(p *item) int {
			n := len(p.kids)
			for _, k := range p.kids {
				if match(k) {
					out = append(out, k)
				}
				n += walk(k) // the tree is no deeper than maxDepth
			}
			return n
		}
		return out, x.spend(walk(it))
	}
	return []*item{it}, nil
}

func dimension(name string) uint8 {
	switch name {
	case "w", "l", "r", "ctrX", "wOff", "lOff", "ctrXOff":
		return tiedW
	case "h", "t", "b", "ctrY", "hOff", "tOff", "ctrYOff":
		return tiedH
	}
	return 0
}

// margin reports the name of a margin of a text box.
func margin(name string) bool {
	return name == "lMarg" || name == "rMarg" || name == "tMarg" || name == "bMarg"
}

// apply sets what the constraints of a placed node say about it and the nodes
// under it (21.4.2.8). Two passes let a constraint use what a later one sets.
func (x *expander) apply(it *item) error {
	for pass := range 2 {
		for _, c := range it.constraints {
			if err := x.spend(1); err != nil {
				return err
			}
			targets, err := x.chosen(it, c.target)
			if err != nil {
				return err
			}
			if len(targets) == 0 {
				continue
			}
			font := c.typ == "primFontSz" || c.typ == "secFontSz"
			if font && c.op == "equ" && (c.target.for_ == "ch" || c.target.for_ == "des") {
				for _, t := range targets {
					if c.typ == "primFontSz" {
						t.fontGroup = c
					} else {
						t.secondGroup = c
					}
				}
			}
			var v float64
			var tied uint8
			var refs []*item
			switch {
			case margin(c.typ) && margin(c.refTyp):
				// One margin as large as another is the same share of the
				// text size.
				refs, err = x.chosen(it, c.ref)
				if err != nil {
					return err
				}
				if len(refs) == 0 {
					continue
				}
				for _, t := range targets {
					from := refs[0]
					if c.ref.for_ == "" || c.ref.for_ == "self" {
						from = t
					}
					if f, ok := from.shares[c.refTyp]; ok {
						if t.shares == nil {
							t.shares = map[string]float64{}
						}
						t.shares[c.typ] = float64(f * c.fact)
					} else if v, ok := from.prop(c.refTyp); ok {
						t.set(c.typ, float64(v*c.fact), 0)
					}
				}
				continue
			case c.refTyp == "connDist" || (c.refTyp == "primFontSz" || c.refTyp == "secFontSz") && !font && c.typ != "w" && c.typ != "h":
				for _, t := range targets {
					if t.shares == nil {
						t.shares = map[string]float64{}
					}
					t.shares[c.typ] = c.fact
				}
				continue
			case c.refTyp != "":
				refs, err = x.chosen(it, c.ref)
				if err != nil {
					return err
				}
				if len(refs) == 0 {
					continue
				}
				if c.typ == "primFontSz" && c.refTyp == "primFontSz" && c.op == "lte" {
					if pass == 0 {
						for _, t := range targets {
							if t != refs[0] && len(t.fontBounds) < 16 {
								t.fontBounds = append(t.fontBounds, fontBound{refs[0], c.fact})
							}
						}
					}
					continue
				}
				v = float64(refs[0].lookup(c.refTyp) * c.fact)
				if refs[0] != it {
					tied = dimension(c.refTyp)
					if tied == 0 {
						tied = refs[0].props[c.refTyp].tied
					}
				}
			case c.hasVal:
				v = c.val
				if !font && (len(c.typ) != 5 || c.typ[:4] != "user") {
					v = float64(v*72) / 25.4 // lengths are millimetres
				}
			case c.op == "" && zeroed(c.typ):
				// Without a value or a reference it is the schema default, 0.
			default:
				continue // only names a value that a rule may set
			}
			for _, t := range targets {
				old, had := t.prop(c.typ)
				switch {
				case had && c.refTyp == "" && !c.hasVal:
					continue // a default does not replace what is set
				case c.op == "gte":
					if had && old >= v {
						continue
					}
				case c.op == "lte":
					if had && old <= v {
						continue
					}
				}
				if t.placed && t != it {
					continue
				}
				if grown := x.grown[t.name]; c.typ == "h" && c.op != "lte" && grown > v {
					t.set(c.typ, grown, tied)
				} else {
					t.set(c.typ, v, tied)
				}
				if c.typ == "h" && c.refTyp == "w" && c.op == "equ" && len(refs) == 1 && refs[0] == t && t.parent == it {
					// A height bound to the width cannot pass the room there
					// is: the width follows it down.
					if it.placed && it.box.h > 0 && v > it.box.h && c.fact > 0 {
						t.set("h", it.box.h, tied)
						t.set("w", it.box.h/c.fact, t.props["w"].tied)
					}
				}
			}
		}
	}
	for _, r := range it.rules {
		if r.typ != "primFontSz" && r.typ != "secFontSz" || !(r.val > 0) || math.IsInf(r.val, 1) {
			continue
		}
		targets, err := x.chosen(it, r.target)
		if err != nil {
			return err
		}
		// A rule that shrinks the text of several nodes shrinks it alike. Those
		// that grow with their text have nothing else to size them together.
		var together *constraint
		if r.typ == "primFontSz" && (r.target.for_ == "ch" || r.target.for_ == "des") {
			together = &constraint{}
		}
		for _, t := range targets {
			if together != nil && t.fontGroup == nil && t.grows() {
				t.fontGroup = together
			}
			t.fontMin = r.val
			t.secondary = r.typ == "secFontSz"
		}
	}
	return nil
}

// grows reports a node that a rule lets grow as high as its text needs: the
// rule "h" with the value INF (ECMA-376 Part 1, 21.4.2.24).
func (it *item) grows() bool {
	return slices.ContainsFunc(it.rules, func(r rule) bool {
		return r.typ == "h" && math.IsInf(r.val, 1) && r.target.forName == "" &&
			(r.target.for_ == "" || r.target.for_ == "self")
	})
}

// zeroed are the properties that a constraint naming nothing else sets to 0.
// Heights are left alone, as rules grow them.
func zeroed(typ string) bool {
	switch typ {
	case "l", "t", "w", "lMarg", "rMarg", "tMarg", "bMarg":
		return true
	}
	return false
}

// presize takes what a node's own constraints say of its size before its
// parent arranges it, such as a height that is a share of its width.
func (x *expander) presize(it *item) error {
	for _, c := range it.constraints {
		if c.typ != "w" && c.typ != "h" || c.target.for_ != "" && c.target.for_ != "self" {
			continue
		}
		if err := x.spend(1); err != nil {
			return err
		}
		if c.ref.for_ != "" && c.ref.for_ != "self" || c.refTyp != "w" && c.refTyp != "h" {
			continue
		}
		var tied uint8
		if c.refTyp != c.typ {
			tied = dimension(c.refTyp)
		}
		v := float64(it.lookup(c.refTyp) * c.fact)
		old, had := it.prop(c.typ)
		if had && (c.op == "gte" && old >= v || c.op == "lte" && old <= v) {
			continue
		}
		it.set(c.typ, v, tied)
	}
	return nil
}

// rescale shrinks or grows what ancestors have set under a node whose box is
// not the size they asked for.
func (x *expander) rescale(it *item, sx, sy float64) error {
	if !(sx > 0) || !(sy > 0) || math.Abs(sx-1) < 1e-9 && math.Abs(sy-1) < 1e-9 {
		return nil
	}
	s := min(sx, sy)
	for _, k := range it.kids {
		if err := x.spend(len(k.props)); err != nil {
			return err
		}
		for name, v := range k.props {
			switch dimension(name) {
			case tiedW:
				v.v = float64(v.v * sx)
			case tiedH:
				v.v = float64(v.v * sy)
			default:
				if strings.HasPrefix(name, "user") && v.tied != 0 {
					v.v = float64(v.v * s)
				}
				switch name {
				case "sp", "sibSp", "secSibSp", "diam":
					v.v = float64(v.v * s)
				}
			}
			k.props[name] = v
		}
		if err := x.rescale(k, sx, sy); err != nil {
			return err
		}
	}
	return nil
}
