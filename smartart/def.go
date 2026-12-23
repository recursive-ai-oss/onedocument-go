package smartart

import (
	"math"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/markup"
)

// The parsed form of a layout definition (ECMA-376 Part 1, 21.4.2).

type defKind uint8

const (
	defLayoutNode defKind = iota + 1
	defForEach
	defChoose
	defBranch // if and else
	defAlg
	defShape
	defPresOf
	defConstraints
	defRules
	defVars
)

type element struct {
	kind           defKind
	name, styleLbl string
	// moveWith names the sibling a layout node follows when it is moved.
	moveWith string
	body     []*element // layout node, forEach, branch; branches of a choose

	iter iterator // forEach, if, presOf
	ref  string   // forEach

	isElse              bool
	func_, arg, op, val string

	alg    string
	params map[string]string

	shape *shapeDef

	constraints []*constraint
	rules       []rule
	vars        map[string]string
}

// iterator holds the attributes that select points (21.4.2.14); each list has
// one entry for every step.
type iterator struct {
	axis, ptType  []string
	st, cnt, step []int
	hideLast      []bool
}

type shapeDef struct {
	geometry string
	rot      float64
	zOrder   int
	hide     bool
	adjust   map[int]float64
}

type selector struct {
	for_, forName, ptType string
}

type constraint struct {
	typ    string
	target selector
	refTyp string
	ref    selector
	op     string
	val    float64
	hasVal bool
	fact   float64
}

type rule struct {
	typ    string
	target selector
	val    float64
}

type definition struct {
	root *element
	// forEach elements by name, for ref.
	named map[string]*element
}

const maxDefElements = 50_000

func parseDefinition(data []byte) (*definition, error) {
	doc, err := markup.Parse(data)
	if err != nil {
		return nil, err
	}
	root := doc.Root()
	if root.LocalName() != "layoutDef" || markup.Canonical(root.NamespaceURI()) != nsDGM {
		return nil, formatError("the layout part is not a layout definition")
	}
	p := &definitionParser{def: &definition{named: map[string]*element{}}}
	n := dgm(root, "layoutNode")
	if n.IsZero() {
		return nil, formatError("the layout definition has no layout node")
	}
	if p.def.root, err = p.element(n, 0); err != nil {
		return nil, err
	}
	return p.def, nil
}

type definitionParser struct {
	def   *definition
	count int
}

func number(s string, or float64) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || !(v > -1e12 && v < 1e12) {
		return or
	}
	return v
}

func integer(s string, or int) int {
	v, err := strconv.Atoi(s)
	if err != nil {
		return or
	}
	return max(-1_000_000, min(v, 1_000_000))
}

func readIterator(n markup.Node) iterator {
	it := iterator{axis: strings.Fields(attr(n, "axis")), ptType: strings.Fields(attr(n, "ptType"))}
	// Each step costs work over the whole tree; no layout needs many.
	if len(it.axis) > 8 {
		it.axis = it.axis[:8]
	}
	for _, s := range strings.Fields(attr(n, "st")) {
		it.st = append(it.st, integer(s, 1))
	}
	for _, s := range strings.Fields(attr(n, "cnt")) {
		it.cnt = append(it.cnt, integer(s, 0))
	}
	for _, s := range strings.Fields(attr(n, "step")) {
		it.step = append(it.step, integer(s, 1))
	}
	for _, s := range strings.Fields(attr(n, "hideLastTrans")) {
		it.hideLast = append(it.hideLast, s != "0" && s != "false")
	}
	return it
}

func readSelector(n markup.Node, forAttr, nameAttr, typeAttr string) selector {
	return selector{for_: attr(n, forAttr), forName: attr(n, nameAttr), ptType: attr(n, typeAttr)}
}

func (p *definitionParser) element(n markup.Node, depth int) (*element, error) {
	p.count++
	if p.count > maxDefElements || depth > 4*maxDepth {
		return nil, limitError("the layout definition is too large")
	}
	e := &element{name: attr(n, "name")}
	switch n.LocalName() {
	case "layoutNode":
		e.kind, e.styleLbl = defLayoutNode, attr(n, "styleLbl")
		e.moveWith = attr(n, "moveWith")
	case "forEach":
		e.kind, e.iter, e.ref = defForEach, readIterator(n), attr(n, "ref")
		if e.name != "" && e.ref == "" {
			p.def.named[e.name] = e
		}
	case "choose":
		e.kind = defChoose
	case "if":
		e.kind, e.iter = defBranch, readIterator(n)
		e.func_, e.arg, e.op, e.val = attr(n, "func"), attr(n, "arg"), attr(n, "op"), attr(n, "val")
	case "else":
		e.kind, e.isElse = defBranch, true
	case "alg":
		e.kind, e.alg, e.params = defAlg, attr(n, "type"), map[string]string{}
		for c := range n.Elements() {
			if c.LocalName() == "param" {
				e.params[attr(c, "type")] = attr(c, "val")
			}
		}
		return e, nil
	case "shape":
		s := &shapeDef{geometry: attr(n, "type"), rot: number(attr(n, "rot"), 0), zOrder: integer(attr(n, "zOrderOff"), 0),
			hide: attr(n, "hideGeom") == "1" || attr(n, "hideGeom") == "true"}
		if s.geometry == "none" {
			s.geometry = ""
		}
		for c := range dgm(n, "adjLst").Elements() {
			if i := integer(attr(c, "idx"), 0); i > 0 && i <= 64 {
				if s.adjust == nil {
					s.adjust = map[int]float64{}
				}
				s.adjust[i] = number(attr(c, "val"), 0)
			}
		}
		e.kind, e.shape = defShape, s
		return e, nil
	case "presOf":
		e.kind, e.iter = defPresOf, readIterator(n)
		return e, nil
	case "constrLst":
		e.kind = defConstraints
		for c := range n.Elements() {
			if c.LocalName() != "constr" {
				continue
			}
			if p.count++; p.count > maxDefElements {
				return nil, limitError("the layout definition is too large")
			}
			k := &constraint{typ: attr(c, "type"), target: readSelector(c, "for", "forName", "ptType"),
				refTyp: attr(c, "refType"), ref: readSelector(c, "refFor", "refForName", "refPtType"),
				op: attr(c, "op"), fact: number(attr(c, "fact"), 1)}
			if k.refTyp == "none" {
				k.refTyp = ""
			}
			if v, ok := c.Attr("", "val"); ok {
				k.val, k.hasVal = number(v, 0), true
			}
			e.constraints = append(e.constraints, k)
		}
		return e, nil
	case "ruleLst":
		e.kind = defRules
		for c := range n.Elements() {
			if c.LocalName() == "rule" && len(e.rules) < 256 {
				// "INF" bounds nothing: as far as needed.
				val := number(attr(c, "val"), -1)
				if attr(c, "val") == "INF" {
					val = math.Inf(1)
				}
				e.rules = append(e.rules, rule{typ: attr(c, "type"), target: readSelector(c, "for", "forName", "ptType"),
					val: val})
			}
		}
		return e, nil
	case "varLst":
		e.kind, e.vars = defVars, readVariables(n)
		return e, nil
	default:
		return nil, nil
	}
	for c := range n.Elements() {
		if markup.Canonical(c.NamespaceURI()) != nsDGM {
			continue
		}
		k, err := p.element(c, depth+1)
		if err != nil {
			return nil, err
		}
		if k != nil {
			e.body = append(e.body, k)
		}
	}
	return e, nil
}

// readVariables reads a varLst or presLayoutVars (21.4.2.31).
func readVariables(n markup.Node) map[string]string {
	out := map[string]string{}
	for c := range n.Elements() {
		name := c.LocalName()
		v, ok := c.Attr("", "val")
		if !ok {
			v = variableDefault(name)
		}
		if name == "bulletEnabled" {
			name = "bulEnabled"
		}
		out[name] = v
	}
	return out
}

func variableDefault(name string) string {
	switch name {
	case "dir":
		return "norm"
	case "chMax", "chPref":
		return "-1"
	case "hierBranch":
		return "std"
	case "animOne":
		return "one"
	case "animLvl":
		return "none"
	case "resizeHandles":
		return "rel"
	}
	return "false"
}
