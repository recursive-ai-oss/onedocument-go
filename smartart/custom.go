package smartart

import "strconv"

// custom is what a user changed by hand on one layout node: the cust
// attributes of the property set of its presentation point (21.4.3.4 and
// ST_PrSetCustVal). The layout runs as the definition says and these are
// applied on top of it.
type custom struct {
	// Scales of the node's width and height.
	scaleX, scaleY float64
	// Offsets, as shares of the node's own width and height.
	offX, offY float64
	// In a cycle, the scale of the radius and the change of the angle as a
	// share of the step between two nodes.
	radius, turn float64
	// Added rotation in degrees.
	angle float64
}

// presentation is the name of a layout node and the point it stands for, which
// is how a presentation point finds it.
type presentation struct{ assoc, name string }

// readCustom returns the adjustments of the presentation points, those of one
// name and point in the order of the points.
func (m *model) readCustom() map[presentation][]*custom {
	out := map[presentation][]*custom{}
	for _, p := range m.order {
		if p.typ != "pres" {
			continue
		}
		pr := dgm(p.node, "prSet")
		changed := false
		share := func(name string, or float64) float64 {
			v, err := strconv.ParseInt(attr(pr, name), 10, 32)
			if err != nil {
				return or
			}
			changed = true
			return float64(max(-10_000_000, min(v, 10_000_000))) / 100000
		}
		c := &custom{
			scaleX: max(0, share("custScaleX", 1)), scaleY: max(0, share("custScaleY", 1)),
			offX:   float64(share("custLinFactX", 0) + share("custLinFactNeighborX", 0)),
			offY:   float64(share("custLinFactY", 0) + share("custLinFactNeighborY", 0)),
			radius: max(0, share("custRadScaleRad", 1)), turn: share("custRadScaleInc", 0),
		}
		if v, err := strconv.ParseInt(attr(pr, "custAng"), 10, 32); err == nil {
			c.angle, changed = float64(v%21600000)/60000, true
		}
		if !changed {
			c = nil
		}
		key := presentation{attr(pr, "presAssocID"), attr(pr, "presName")}
		out[key] = append(out[key], c)
	}
	return out
}

// follow gives a node that moves with a sibling what the user did to that one
// (moveWith, 21.4.2.19).
func (x *expander) follow(it *item) error {
	if err := x.spend(len(it.kids)); err != nil {
		return err
	}
	var changed map[string]*custom
	for _, k := range it.kids {
		if k.cust != nil {
			if changed == nil {
				changed = map[string]*custom{}
			}
			changed[k.name] = k.cust
		}
	}
	for _, k := range it.kids {
		if k.cust == nil && k.moveWith != "" {
			k.cust = changed[k.moveWith]
		}
		if err := x.follow(k); err != nil { // no deeper than maxDepth
			return err
		}
	}
	return nil
}

// scales returns the factors the user put on the node's width and height.
func (it *item) scales() (float64, float64) {
	if it.cust == nil {
		return 1, 1
	}
	return it.cust.scaleX, it.cust.scaleY
}

// customise changes the box a node was given as the user did by hand. A box
// that already holds the scaled size, as in a flow, is only moved.
func (it *item) customise(box rect) rect {
	c := it.cust
	if c == nil {
		return box
	}
	if !it.sized {
		w, h := float64(box.w*c.scaleX), float64(box.h*c.scaleY)
		box = rect{box.cx() - float64(w/2), box.cy() - float64(h/2), w, h}
	}
	box.x += float64(box.w * c.offX)
	box.y += float64(box.h * c.offY)
	return box
}
