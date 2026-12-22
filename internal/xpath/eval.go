package xpath

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// maxString bounds a string an expression builds, and maxTotal the
	// strings of a result together.
	maxString = 1 << 20
	maxTotal  = 16 << 20
)

// A value is a nodeSet, a string, a float64 or a bool.
type value any

// nodeSet holds node numbers in document order, each once.
type nodeSet []int32

type context struct {
	node      int32
	pos, size int
}

type evaluation struct {
	d    *Document
	step func(int)
}

// stringOf is the string-value of a node (section 5).
func (ev *evaluation) stringOf(i int32) string {
	n := &ev.d.nodes[i]
	if n.kind != rootNode && n.kind != elementNode {
		ev.step(1 + len(n.value)/64)
		return n.value
	}
	ev.step(int(n.end - i))
	var b strings.Builder
	for j := i + 1; j < n.end; j++ {
		if t := &ev.d.nodes[j]; t.kind == textNode {
			ev.step(len(t.value) / 64)
			b.WriteString(t.value)
		}
	}
	return b.String()
}

func (ev *evaluation) text(v value) string {
	switch x := v.(type) {
	case nodeSet:
		if len(x) == 0 {
			return ""
		}
		return ev.stringOf(x[0])
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	}
	switch x := v.(float64); {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Infinity"
	case math.IsInf(x, -1):
		return "-Infinity"
	case x == 0:
		return "0"
	default:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
}

// parseNumber reads the Number of section 4.4: digits with an optional minus
// sign and fraction, and nothing else.
func parseNumber(s string) float64 {
	s = strings.Trim(s, " \t\r\n")
	digits := strings.TrimPrefix(s, "-")
	if digits == "" || digits == "." || strings.Count(digits, ".") > 1 || strings.Trim(digits, "0123456789.") != "" {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

func (ev *evaluation) number(v value) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case bool:
		if x {
			return 1
		}
		return 0
	}
	return parseNumber(ev.text(v))
}

func (ev *evaluation) boolean(v value) bool {
	switch x := v.(type) {
	case nodeSet:
		return len(x) > 0
	case string:
		return x != ""
	case float64:
		return x != 0 && !math.IsNaN(x)
	}
	return v.(bool)
}

func (ev *evaluation) set(e *expr, c context) (nodeSet, error) {
	v, err := ev.eval(e, c)
	if err != nil {
		return nil, err
	}
	s, ok := v.(nodeSet)
	if !ok {
		return nil, errType
	}
	return s, nil
}

func (ev *evaluation) eval(e *expr, c context) (value, error) {
	ev.step(1)
	switch e.op {
	case opLiteral:
		return e.text, nil
	case opNumber:
		return e.number, nil
	case opRoot:
		return nodeSet{0}, nil
	case opPath:
		return ev.path(e, c)
	case opFilter:
		s, err := ev.set(e.args[0], c)
		if err != nil {
			return nil, err
		}
		return ev.filter(s, e.preds)
	case opUnion:
		a, err := ev.set(e.args[0], c)
		if err != nil {
			return nil, err
		}
		b, err := ev.set(e.args[1], c)
		if err != nil {
			return nil, err
		}
		return ev.ordered(append(slices.Clone(a), b...)), nil
	case opCall:
		return ev.call(e, c)
	}
	a, err := ev.eval(e.args[0], c)
	if err != nil {
		return nil, err
	}
	switch e.op {
	case opNegate:
		return -ev.number(a), nil
	case opOr:
		if ev.boolean(a) {
			return true, nil
		}
	case opAnd:
		if !ev.boolean(a) {
			return false, nil
		}
	}
	b, err := ev.eval(e.args[1], c)
	if err != nil {
		return nil, err
	}
	switch e.op {
	case opOr, opAnd:
		return ev.boolean(b), nil
	case opAdd:
		return ev.number(a) + ev.number(b), nil
	case opSubtract:
		return ev.number(a) - ev.number(b), nil
	case opMultiply:
		return ev.number(a) * ev.number(b), nil
	case opDivide:
		return ev.number(a) / ev.number(b), nil
	case opModulo:
		return math.Mod(ev.number(a), ev.number(b)), nil
	}
	return ev.compare(e.op, a, b), nil
}

// compare follows section 3.4: a comparison with a node-set holds when it
// holds for some node.
func (ev *evaluation) compare(o op, a, b value) bool {
	if s, ok := a.(nodeSet); ok {
		if _, both := b.(nodeSet); !both {
			if flag, ok := b.(bool); ok {
				return ev.compare(o, len(s) > 0, flag)
			}
		}
		for _, n := range s {
			if ev.compare(o, ev.stringOf(n), b) {
				return true
			}
		}
		return false
	}
	if s, ok := b.(nodeSet); ok {
		if flag, ok := a.(bool); ok {
			return ev.compare(o, flag, len(s) > 0)
		}
		for _, n := range s {
			if ev.compare(o, a, ev.stringOf(n)) {
				return true
			}
		}
		return false
	}
	ev.step(1)
	if o == opEqual || o == opNotEqual {
		var same bool
		_, ab := a.(bool)
		_, bb := b.(bool)
		_, an := a.(float64)
		_, bn := b.(float64)
		switch {
		case ab || bb:
			same = ev.boolean(a) == ev.boolean(b)
		case an || bn:
			same = ev.number(a) == ev.number(b)
		default:
			same = ev.text(a) == ev.text(b)
		}
		return same == (o == opEqual)
	}
	x, y := ev.number(a), ev.number(b)
	switch o {
	case opLess:
		return x < y
	case opLessEqual:
		return x <= y
	case opGreater:
		return x > y
	}
	return x >= y
}

// ordered sorts nodes into document order and drops repeats.
func (ev *evaluation) ordered(s nodeSet) nodeSet {
	ev.step(len(s))
	slices.Sort(s)
	return slices.Compact(s)
}

// filter applies predicates to nodes listed in the order their positions
// count.
func (ev *evaluation) filter(s nodeSet, preds []*expr) (nodeSet, error) {
	for _, p := range preds {
		var kept nodeSet
		for i, n := range s {
			v, err := ev.eval(p, context{n, i + 1, len(s)})
			if err != nil {
				return nil, err
			}
			keep := false
			if f, ok := v.(float64); ok {
				keep = f == float64(i+1)
			} else {
				keep = ev.boolean(v)
			}
			if keep {
				kept = append(kept, n)
			}
		}
		s = kept
	}
	return s, nil
}

func (ev *evaluation) path(e *expr, c context) (value, error) {
	current := nodeSet{c.node}
	if len(e.args) > 0 {
		s, err := ev.set(e.args[0], c)
		if err != nil {
			return nil, err
		}
		current = s
	}
	for i := range e.steps {
		s := &e.steps[i]
		space := ""
		if s.prefix != "" {
			uri, ok := ev.d.prefixes[s.prefix]
			if !ok {
				return nil, errSyntax
			}
			space = uri
		}
		var next nodeSet
		for _, n := range current {
			found := ev.axis(n, s, space)
			found, err := ev.filter(found, s.preds)
			if err != nil {
				return nil, err
			}
			next = append(next, found...)
			// Steps from many nodes can reach the same ones many times.
			if len(next) > 2*len(ev.d.nodes) {
				next = ev.ordered(next)
			}
		}
		current = ev.ordered(next)
	}
	return current, nil
}

// axis lists the nodes on an axis from n that pass the node test, nearest
// first on the reverse axes.
func (ev *evaluation) axis(n int32, s *step, space string) nodeSet {
	nodes := ev.d.nodes
	var out nodeSet
	add := func(i int32) {
		ev.step(1)
		x := &nodes[i]
		principal := elementNode
		if s.axis == axisAttribute {
			principal = attributeNode
		}
		var ok bool
		switch s.test {
		case testName:
			ok = x.kind == principal && x.local() == s.local && x.space == space
		case testAny:
			ok = x.kind == principal
		case testSpace:
			ok = x.kind == principal && x.space == space
		case testNode:
			ok = true
		case testText:
			ok = x.kind == textNode
		case testComment:
			ok = x.kind == commentNode
		case testProcessed:
			ok = x.kind == piNode && (s.local == "" || x.name == s.local)
		}
		if ok {
			out = append(out, i)
		}
	}
	// within adds the nodes of [from, to) that are not attributes.
	within := func(from, to int32) {
		for i := from; i < to; i++ {
			if nodes[i].kind != attributeNode {
				add(i)
			} else {
				ev.step(1)
			}
		}
	}
	at := &nodes[n]
	switch s.axis {
	case axisSelf:
		add(n)
	case axisChild:
		for i := n + 1; i < at.end; i = nodes[i].end {
			if nodes[i].kind != attributeNode {
				add(i)
			} else {
				ev.step(1)
			}
		}
	case axisAttribute:
		for i := n + 1; i < at.end && nodes[i].kind == attributeNode; i++ {
			add(i)
		}
	case axisDescendant:
		within(n+1, at.end)
	case axisDescendantOrSelf:
		add(n)
		within(n+1, at.end)
	case axisParent:
		if at.parent >= 0 {
			add(at.parent)
		}
	case axisAncestor, axisAncestorOrSelf:
		if s.axis == axisAncestorOrSelf {
			add(n)
		}
		for i := at.parent; i >= 0; i = nodes[i].parent {
			add(i)
		}
	case axisFollowingSibling:
		if at.parent >= 0 && at.kind != attributeNode {
			for i := at.end; i < nodes[at.parent].end; i = nodes[i].end {
				add(i)
			}
		}
	case axisPrecedingSibling:
		if at.parent >= 0 && at.kind != attributeNode {
			for i := at.parent + 1; i < n; i = nodes[i].end {
				if nodes[i].kind != attributeNode {
					add(i)
				} else {
					ev.step(1)
				}
			}
			slices.Reverse(out)
		}
	case axisFollowing:
		within(at.end, int32(len(nodes)))
	case axisPreceding:
		ancestor := at.parent
		for i := n - 1; i > 0; i-- {
			if i == ancestor {
				ancestor = nodes[i].parent
				continue
			}
			if nodes[i].kind != attributeNode {
				add(i)
			} else {
				ev.step(1)
			}
		}
	}
	return out
}

type function struct{ min, max int } // max < 0: any number

// functions is the core library (section 4).
var functions = map[string]function{
	"last": {0, 0}, "position": {0, 0}, "count": {1, 1}, "id": {1, 1}, "local-name": {0, 1},
	"namespace-uri": {0, 1}, "name": {0, 1}, "string": {0, 1}, "concat": {2, -1}, "starts-with": {2, 2},
	"contains": {2, 2}, "substring-before": {2, 2}, "substring-after": {2, 2}, "substring": {2, 3},
	"string-length": {0, 1}, "normalize-space": {0, 1}, "translate": {3, 3}, "boolean": {1, 1}, "not": {1, 1},
	"true": {0, 0}, "false": {0, 0}, "lang": {1, 1}, "number": {0, 1}, "sum": {1, 1}, "floor": {1, 1},
	"ceiling": {1, 1}, "round": {1, 1},
}

// round is the round function of section 4.4: halves go up.
func round(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return f
	}
	r := math.Floor(f)
	if f-r >= 0.5 {
		r++
	}
	return r
}

func (ev *evaluation) call(e *expr, c context) (value, error) {
	args := make([]value, len(e.args))
	for i, a := range e.args {
		v, err := ev.eval(a, c)
		if err != nil {
			return nil, err
		}
		args[i] = v
	}
	// The functions whose argument is the context node when left out.
	if len(args) == 0 {
		switch e.text {
		case "local-name", "namespace-uri", "name", "string", "string-length", "normalize-space", "number":
			args = []value{nodeSet{c.node}}
		}
	}
	text := func(i int) string {
		s := ev.text(args[i])
		ev.step(len(s) / 64)
		return s
	}
	switch e.text {
	case "last":
		return float64(c.size), nil
	case "position":
		return float64(c.pos), nil
	case "count", "sum", "local-name", "namespace-uri", "name":
		s, ok := args[0].(nodeSet)
		if !ok {
			return nil, errType
		}
		switch e.text {
		case "count":
			return float64(len(s)), nil
		case "sum":
			total := 0.0
			for _, n := range s {
				total += parseNumber(ev.stringOf(n))
			}
			return total, nil
		}
		if len(s) == 0 {
			return "", nil
		}
		switch n := &ev.d.nodes[s[0]]; e.text {
		case "local-name":
			return n.local(), nil
		case "name":
			return n.name, nil
		default:
			return n.space, nil
		}
	case "id":
		// Only a document type declaration names identifiers.
		return nodeSet(nil), nil
	case "string":
		return text(0), nil
	case "concat":
		var b strings.Builder
		for i := range args {
			s := text(i)
			if b.Len()+len(s) > maxString {
				return nil, errTooLong
			}
			b.WriteString(s)
		}
		return b.String(), nil
	case "starts-with":
		return strings.HasPrefix(text(0), text(1)), nil
	case "contains":
		return strings.Contains(text(0), text(1)), nil
	case "substring-before":
		before, _, ok := strings.Cut(text(0), text(1))
		if !ok {
			before = ""
		}
		return before, nil
	case "substring-after":
		_, after, _ := strings.Cut(text(0), text(1))
		return after, nil
	case "substring":
		s := text(0)
		from := round(ev.number(args[1]))
		to := math.Inf(1)
		if len(args) > 2 {
			to = from + round(ev.number(args[2]))
		}
		var b strings.Builder
		pos := 1.0
		for _, r := range s {
			if pos >= from && pos < to {
				b.WriteRune(r)
			}
			pos++
		}
		return b.String(), nil
	case "string-length":
		return float64(utf8.RuneCountInString(text(0))), nil
	case "normalize-space":
		return strings.Join(strings.FieldsFunc(text(0), func(r rune) bool {
			return r == ' ' || r == '\t' || r == '\r' || r == '\n'
		}), " "), nil
	case "translate":
		s, from, to := text(0), []rune(text(1)), []rune(text(2))
		with := make(map[rune]rune, len(from))
		for i, r := range from {
			if _, seen := with[r]; !seen {
				with[r] = -1
				if i < len(to) {
					with[r] = to[i]
				}
			}
		}
		return strings.Map(func(r rune) rune {
			if x, ok := with[r]; ok {
				return x
			}
			return r
		}, s), nil
	case "boolean":
		return ev.boolean(args[0]), nil
	case "not":
		return !ev.boolean(args[0]), nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	case "lang":
		want := strings.ToLower(text(0))
		for n := c.node; n >= 0; n = ev.d.nodes[n].parent {
			for i := n + 1; i < ev.d.nodes[n].end && ev.d.nodes[i].kind == attributeNode; i++ {
				ev.step(1)
				if a := &ev.d.nodes[i]; a.name == "xml:lang" {
					got := strings.ToLower(a.value)
					return got == want || strings.HasPrefix(got, want+"-"), nil
				}
			}
		}
		return false, nil
	case "number":
		return ev.number(args[0]), nil
	case "floor":
		return math.Floor(ev.number(args[0])), nil
	case "ceiling":
		return math.Ceil(ev.number(args[0])), nil
	}
	return round(ev.number(args[0])), nil
}
