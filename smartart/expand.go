package smartart

import (
	"context"
	"strconv"
	"strings"
)

// item is a layout node made for one point: the presentation tree that the
// definition and the data give.
type item struct {
	name, styleLbl string
	moveWith       string
	pt             *dnode
	alg            string
	params         map[string]string
	shape          *shapeDef
	// of are the points the node presents.
	of []*dnode
	// selects reports a presOf that says which points to take, even if none.
	selects     bool
	constraints []*constraint
	rules       []rule
	vars        map[string]string
	// cust is what the user changed on this node; sized that its box already
	// has the user's scale.
	cust *custom
	// inner is where a composite lies in the room a hierarchy gives it, when
	// parts of it stick out.
	inner  *rect
	sized  bool
	parent *item
	kids   []*item

	layoutState
}

// ptype is the point type the node stands for.
func (it *item) ptype() string { return it.pt.typ }

type scope struct {
	pt       *dnode
	pos, cnt int
	depth    int
}

type expander struct {
	ctx   context.Context
	def   *definition
	data  *model
	count int
	steps int
	// What the user changed, by presentation point.
	custom map[presentation][]*custom
	// The variables the data model stores for a point.
	stored map[string]map[string]string
	// The height that the text of nodes of a name asked for, of those a rule
	// lets grow; nil on the first pass, which finds them.
	grown map[string]float64
	needs map[string]float64
	// The height of the frame, the most a node may grow to.
	frame float64
}

func (x *expander) spend(n int) error {
	x.steps += n + 1
	if x.steps > maxSteps {
		return limitError("the layout takes too many steps")
	}
	return x.ctx.Err()
}

func (x *expander) run() (*item, error) {
	x.stored = map[string]map[string]string{}
	merge := func(id string, vars map[string]string) {
		if x.stored[id] == nil {
			x.stored[id] = map[string]string{}
		}
		for k, v := range vars {
			x.stored[id][k] = v
		}
	}
	for _, p := range x.data.order {
		pr := dgm(p.node, "prSet")
		vars := dgm(pr, "presLayoutVars")
		if vars.IsZero() {
			continue
		}
		switch p.typ {
		case "pres":
			merge(attr(pr, "presAssocID"), readVariables(vars))
		default:
			merge(p.id, readVariables(vars))
		}
	}
	x.custom = x.data.readCustom()
	root := x.def.root
	it := &item{name: root.name, styleLbl: root.styleLbl, pt: x.data.root}
	x.count = 1
	x.adopt(it)
	if err := x.body(it, root.body, scope{pt: x.data.root, pos: 1, cnt: 1}); err != nil {
		return nil, err
	}
	return it, x.follow(it)
}

// adopt gives a new node the next adjustment of its name and point.
func (x *expander) adopt(it *item) {
	key := presentation{it.pt.id, it.name}
	if all := x.custom[key]; len(all) > 0 {
		it.cust = all[0]
		if len(all) > 1 {
			x.custom[key] = all[1:]
		}
	}
}

// body applies the elements of a layout node, forEach or branch to it.
func (x *expander) body(it *item, body []*element, s scope) error {
	if s.depth > 2*maxDepth {
		return limitError("the layout nests too deep")
	}
	for _, e := range body {
		if err := x.spend(1); err != nil {
			return err
		}
		switch e.kind {
		case defAlg:
			it.alg, it.params = e.alg, e.params
		case defShape:
			it.shape = e.shape
		case defPresOf:
			if len(e.iter.axis) > 0 {
				of, err := x.eval(e.iter, s.pt)
				if err != nil {
					return err
				}
				it.of, it.selects = of, true
			}
		case defConstraints:
			if err := x.spend(len(e.constraints)); err != nil {
				return err
			}
			it.constraints = append(it.constraints, e.constraints...)
		case defRules:
			it.rules = append(it.rules, e.rules...)
		case defVars:
			it.vars = e.vars
		case defLayoutNode:
			x.count++
			depth := 0
			for p := it; p != nil; p = p.parent {
				depth++
			}
			if x.count > maxItems || depth >= maxDepth {
				return limitError("the layout makes too many nodes")
			}
			k := &item{name: e.name, styleLbl: e.styleLbl, moveWith: e.moveWith, pt: s.pt, parent: it}
			it.kids = append(it.kids, k)
			x.adopt(k)
			inner := s
			inner.depth++
			if err := x.body(k, e.body, inner); err != nil {
				return err
			}
		case defForEach:
			loop := e
			if e.ref != "" {
				if loop = x.def.named[e.ref]; loop == nil {
					continue
				}
			}
			set, err := x.eval(loop.iter, s.pt)
			if err != nil {
				return err
			}
			for i, p := range set {
				if err := x.body(it, loop.body, scope{pt: p, pos: i + 1, cnt: len(set), depth: s.depth + 1}); err != nil {
					return err
				}
			}
		case defChoose:
			for _, branch := range e.body {
				if branch.kind != defBranch {
					continue
				}
				ok := branch.isElse
				if !ok {
					var err error
					if ok, err = x.test(branch, it, s); err != nil {
						return err
					}
				}
				if ok {
					inner := s
					inner.depth++
					if err := x.body(it, branch.body, inner); err != nil {
						return err
					}
					break
				}
			}
		}
	}
	return nil
}

// variable is the value of a layout variable: what the data model stores for
// the point or for the document, else what the nearest layout node declares
// (21.4.6).
func (x *expander) variable(name string, it *item, pt *dnode) string {
	if v, ok := x.stored[pt.id][name]; ok {
		return v
	}
	if v, ok := x.stored[x.data.root.id][name]; ok {
		return v
	}
	for ; it != nil; it = it.parent {
		if v, ok := it.vars[name]; ok {
			return v
		}
	}
	return variableDefault(name)
}

// test evaluates the condition of an if (21.4.2.15).
func (x *expander) test(e *element, it *item, s scope) (bool, error) {
	var got int
	var text string
	switch e.func_ {
	case "var":
		text = x.variable(e.arg, it, s.pt)
		got = integer(text, 0)
	case "cnt":
		set, err := x.eval(e.iter, s.pt)
		if err != nil {
			return false, err
		}
		got = len(set)
	case "pos":
		got = s.pos
	case "revPos":
		got = s.cnt - s.pos + 1
	case "posEven":
		if s.pos%2 == 0 {
			got = 1
		}
	case "posOdd":
		got = s.pos % 2
	case "depth":
		got = s.pt.depth
	case "maxDepth":
		set := []*dnode{s.pt}
		// Depths count from the point the last step starts at: with "par des"
		// that is the parent.
		base := s.pt
		if n := len(e.iter.axis); n > 1 {
			before := e.iter
			before.axis = before.axis[:n-1]
			from, err := x.eval(before, s.pt)
			if err != nil {
				return false, err
			}
			if len(from) > 0 {
				base = from[0]
			}
		}
		if len(e.iter.axis) > 0 {
			var err error
			if set, err = x.eval(e.iter, s.pt); err != nil {
				return false, err
			}
		}
		for len(set) > 0 {
			k := set[len(set)-1]
			set = set[:len(set)-1]
			if err := x.spend(1); err != nil {
				return false, err
			}
			got = max(got, k.depth-base.depth)
			set = append(set, k.kids...)
		}
	default:
		return false, nil
	}
	if e.func_ != "var" {
		text = strconv.Itoa(got)
	}
	want, err := strconv.Atoi(e.val)
	if err != nil {
		switch e.val {
		case "true":
			want, err = 1, nil
		case "false":
			want, err = 0, nil
		}
		switch text {
		case "true", "1":
			got, text = 1, "1"
		case "false", "0":
			got, text = 0, "0"
		}
	}
	if err != nil {
		switch e.op {
		case "equ":
			return strings.EqualFold(text, e.val), nil
		case "neq":
			return !strings.EqualFold(text, e.val), nil
		}
		return false, nil
	}
	switch e.op {
	case "equ":
		return got == want, nil
	case "neq":
		return got != want, nil
	case "gt":
		return got > want, nil
	case "lt":
		return got < want, nil
	case "gte":
		return got >= want, nil
	case "lte":
		return got <= want, nil
	}
	return false, nil
}

func last[T any](s []T, i int, or T) T {
	if i < len(s) {
		return s[i]
	}
	return or
}

// eval walks the steps of an iterator from a point (21.4.7.6).
func (x *expander) eval(it iterator, from *dnode) ([]*dnode, error) {
	current := []*dnode{from}
	for i, axis := range it.axis {
		ptType := last(it.ptType, i, "all")
		hide := last(it.hideLast, i, true)
		st, cnt, step := last(it.st, i, 1), last(it.cnt, i, 0), last(it.step, i, 1)
		if step == 0 {
			step = 1
		}
		var next []*dnode
		for _, c := range current {
			seq, err := x.axis(c, axis)
			if err != nil {
				return nil, err
			}
			if err := x.spend(len(seq)); err != nil {
				return nil, err
			}
			found := seq[:0:0]
			for _, n := range seq {
				// The transition after the last child (21.4.2.14).
				if hide && n.typ == "sibTrans" && n.of.index == len(n.parent.kids)-1 {
					continue
				}
				if matches(n.typ, ptType) {
					found = append(found, n)
				}
			}
			// st counts from 1, or from the end when negative.
			at := st - 1
			if st < 0 {
				at = len(found) + st
			}
			for taken := 0; at >= 0 && at < len(found) && (cnt <= 0 || taken < cnt); at, taken = at+step, taken+1 {
				next = append(next, found[at])
			}
		}
		if len(next) > maxPoints {
			return nil, limitError("an axis selects too many points")
		}
		current = next
	}
	if len(it.axis) == 0 {
		return nil, nil
	}
	return current, nil
}

// matches applies a point type of ST_ElementType (21.4.7.24).
func matches(typ, want string) bool {
	switch want {
	case "all", "":
		return true
	case "node":
		return typ == "node" || typ == "asst"
	case "norm":
		return typ == "node"
	case "nonNorm":
		return typ != "node"
	case "nonAsst":
		return typ == "node"
	}
	return typ == want
}

// sequence is the children of a point with their transitions, in order.
func sequence(n *dnode) []*dnode {
	out := make([]*dnode, 0, 3*len(n.kids))
	for _, k := range n.kids {
		out = append(out, k.par, k, k.sib)
	}
	return out
}

// descendants appends those of n in document order, stopping at a bound.
func descendants(out []*dnode, n *dnode) []*dnode {
	for _, k := range n.kids {
		if len(out) > maxPoints {
			break
		}
		out = append(out, k.par, k)
		out = descendants(out, k) // the tree is no deeper than maxDepth
		out = append(out, k.sib)
	}
	return out
}

// siblings splits the sequence around a point's place in its parent.
func siblings(n *dnode) (before, after []*dnode) {
	if n.parent == nil {
		return nil, nil
	}
	seq := sequence(n.parent)
	var at int
	switch {
	case n.of == nil:
		at = 3*n.index + 1
	case n.typ == "parTrans":
		at = 3 * n.of.index
	default:
		at = 3*n.of.index + 2
	}
	return seq[:at], seq[at+1:]
}

func (x *expander) axis(n *dnode, axis string) ([]*dnode, error) {
	switch axis {
	case "self":
		return []*dnode{n}, nil
	case "ch":
		return sequence(n), nil
	case "des":
		return descendants(nil, n), nil
	case "desOrSelf":
		return descendants([]*dnode{n}, n), nil
	case "par":
		if n.parent != nil {
			return []*dnode{n.parent}, nil
		}
	case "ancst", "ancstOrSelf":
		var out []*dnode
		if axis == "ancstOrSelf" {
			out = append(out, n)
		}
		for p := n.parent; p != nil; p = p.parent {
			out = append(out, p)
		}
		return out, nil
	case "followSib":
		_, after := siblings(n)
		return after, nil
	case "precedSib":
		// In document order: layouts take the nearest one with st="-1".
		before, _ := siblings(n)
		return before, nil
	case "follow", "preced":
		all := descendants(nil, x.data.root)
		if err := x.spend(len(all)); err != nil {
			return nil, err
		}
		for i, p := range all {
			if p != n {
				continue
			}
			if axis == "follow" {
				return all[i+1:], nil
			}
			return all[:i], nil
		}
	case "root":
		return []*dnode{x.data.root}, nil
	}
	return nil, nil
}
