package pcre

import (
	"fmt"
	"unicode/utf8"
)

// maxProgram bounds the compiled size, which counted repeats of groups can
// multiply.
const maxProgram = 1 << 16

type opcode uint8

const (
	opChar     opcode = iota // consume r
	opClass                  // consume a member of set
	opNewline                // consume a newline sequence
	opAssert                 // test assert
	opSplit                  // try x, then y
	opJump                   // go to x
	opSave                   // state[x] = position
	opRestore                // position = state[x]
	opGroup                  // group x matched from state[y] to here
	opProgress               // go to y if nothing was consumed since state[x]
	opEnter                  // mark the backtrack stack
	opCut                    // drop the choices made since the mark
	opFail
	opBack    // move back at least min and at most max characters
	opRepeat  // consume a single item several times
	opArrive  // the position is state[x] again
	opBackref // consume what group x matched
	opCall    // run group x, whose code starts at y
	opReturn  // end of group x
	opIfGroup // go to y unless group x has matched
	opIfInRec // go to y unless in a recursion (into group x when x >= 0)
	opKeep    // restart the reported match here
	opMatch
)

type inst struct {
	op     opcode
	fold   bool
	assert assertKind
	mode   repeatMode
	r      rune
	set    *class
	x, y   int
	min    int
	max    int // -1 for no limit
}

// Regexp is a compiled pattern. It may be used by many goroutines at once.
type Regexp struct {
	prog    []inst
	groups  int
	names   map[string]int
	nstate  int
	literal rune // every match starts with this character, or -1
}

// Size returns the number of instructions of the compiled pattern.
func (re *Regexp) Size() int { return len(re.prog) }

// NumGroups returns the number of capturing groups.
func (re *Regexp) NumGroups() int { return re.groups }

// GroupIndex returns the number of the group of that name, or -1.
func (re *Regexp) GroupIndex(name string) int {
	if n, ok := re.names[name]; ok {
		return n
	}
	return -1
}

// Compile parses a pattern. With caseless set, letters match either case, as
// with PCRE2_CASELESS. The error wraps [ErrSyntax] or [ErrLimit].
func Compile(pattern string, caseless bool) (re *Regexp, err error) {
	if utf8.RuneCountInString(pattern) > maxPattern {
		return nil, fmt.Errorf("%w: pattern too long", ErrLimit)
	}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok {
				panic(r)
			}
			re, err = nil, e
		}
	}()
	p := &parser{in: []rune(pattern), names: map[string]int{}, flags: flags{caseless: caseless}}
	root := p.alternation(false)
	if p.pos < len(p.in) {
		p.fail("unmatched )")
	}
	for _, n := range p.refs {
		if n.name != "" {
			g, ok := p.names[n.name]
			if !ok {
				p.fail("reference to a missing group")
			}
			n.n = g
		}
		if n.n > p.groups || n.n < 0 {
			p.fail("reference to a missing group")
		}
	}
	c := &compiler{entry: make([]int, p.groups+1), nstate: 2 * (p.groups + 1)}
	for i := range c.entry {
		c.entry[i] = -1
	}
	c.entry[0] = 0
	c.emit(root)
	c.add(inst{op: opReturn})
	c.add(inst{op: opMatch})
	for _, at := range c.calls {
		c.prog[at].y = c.entry[c.prog[at].x]
		if c.prog[at].y < 0 {
			p.fail("call of a missing group")
		}
	}
	re = &Regexp{prog: c.prog, groups: p.groups, names: p.names, nstate: c.nstate, literal: -1}
	if first := c.prog[0]; first.op == opChar && !first.fold {
		re.literal = first.r
	}
	return re, nil
}

type compiler struct {
	prog    []inst
	entry   []int // where each group's code starts
	calls   []int
	nstate  int
	emitted int
}

func (c *compiler) add(i inst) int {
	if len(c.prog) >= maxProgram {
		panic(fmt.Errorf("%w: pattern too large", ErrLimit))
	}
	c.prog = append(c.prog, i)
	return len(c.prog) - 1
}

func (c *compiler) here() int { return len(c.prog) }

func (c *compiler) register() int {
	c.nstate++
	return c.nstate - 1
}

func (c *compiler) emit(n *node) {
	// Repeats of empty nodes add no instructions, so the work of compiling is
	// bounded apart from the program size.
	if c.emitted++; c.emitted > 4*maxProgram {
		panic(fmt.Errorf("%w: pattern too large", ErrLimit))
	}
	if n == nil {
		return
	}
	switch n.kind {
	case nLiteral:
		c.add(inst{op: opChar, r: n.r, fold: n.fold})
	case nClass:
		c.add(inst{op: opClass, set: n.set, fold: n.fold})
	case nNewline:
		c.add(inst{op: opNewline})
	case nAssert:
		c.add(inst{op: opAssert, assert: n.assert})
	case nKeep:
		c.add(inst{op: opKeep})
	case nFail:
		c.add(inst{op: opFail})
	case nConcat:
		for _, s := range n.sub {
			c.emit(s)
		}
	case nAlternate:
		var ends []int
		for i, s := range n.sub {
			if i == len(n.sub)-1 {
				c.emit(s)
				break
			}
			split := c.add(inst{op: opSplit})
			c.prog[split].x = c.here()
			c.emit(s)
			ends = append(ends, c.add(inst{op: opJump}))
			c.prog[split].y = c.here()
		}
		for _, e := range ends {
			c.prog[e].x = c.here()
		}
	case nCapture:
		if c.entry[n.n] < 0 {
			c.entry[n.n] = c.here()
		}
		// The bounds are recorded when the group closes, so that until then a
		// reference to it sees what it matched before.
		opened := c.register()
		c.add(inst{op: opSave, x: opened})
		c.emit(n.sub[0])
		c.add(inst{op: opGroup, x: n.n, y: opened})
		c.add(inst{op: opReturn, x: n.n})
	case nAtomic:
		c.add(inst{op: opEnter})
		c.emit(n.sub[0])
		c.add(inst{op: opCut})
	case nLook:
		c.look(n)
	case nRepeat:
		c.repeat(n)
	case nBackref:
		c.add(inst{op: opBackref, x: n.n, fold: n.fold})
	case nCall:
		c.calls = append(c.calls, c.add(inst{op: opCall, x: n.n}))
	case nCond:
		c.condition(n)
	}
}

// body emits what a lookaround has to match.
func (c *compiler) body(n *node, start int) {
	if !n.behind {
		c.emit(n.sub[0])
		return
	}
	// Each alternative of a lookbehind starts its own distance back and must
	// end where the lookbehind began.
	alts := []*node{n.sub[0]}
	if n.sub[0].kind == nAlternate {
		alts = n.sub[0].sub
	}
	var ends []int
	for i, a := range alts {
		lo, hi, ok := lengths(a)
		if !ok || lo != hi && hi > maxBehind {
			panic(fmt.Errorf("%w: lookbehind without a bounded length", ErrSyntax))
		}
		split := -1
		if i < len(alts)-1 {
			split = c.add(inst{op: opSplit})
			c.prog[split].x = c.here()
		}
		c.add(inst{op: opBack, min: lo, max: hi})
		c.emit(a)
		if lo != hi {
			c.add(inst{op: opArrive, x: start})
		}
		if split >= 0 {
			ends = append(ends, c.add(inst{op: opJump}))
			c.prog[split].y = c.here()
		}
	}
	for _, e := range ends {
		c.prog[e].x = c.here()
	}
}

// assertion emits a test of a lookaround: yes runs when the body matches and
// no when it doesn't. The position is unchanged for both.
func (c *compiler) assertion(n *node, matched, unmatched func()) {
	reg := c.register()
	c.add(inst{op: opSave, x: reg})
	c.add(inst{op: opEnter})
	split := c.add(inst{op: opSplit})
	c.prog[split].x = c.here()
	c.body(n, reg)
	c.add(inst{op: opCut})
	c.add(inst{op: opRestore, x: reg})
	matched()
	end := c.add(inst{op: opJump})
	c.prog[split].y = c.here()
	c.add(inst{op: opCut})
	unmatched()
	c.prog[end].x = c.here()
}

func (c *compiler) look(n *node) {
	nothing, fail := func() {}, func() { c.add(inst{op: opFail}) }
	if n.negate {
		c.assertion(n, fail, nothing)
	} else {
		c.assertion(n, nothing, fail)
	}
}

func (c *compiler) condition(n *node) {
	yes, no := func() { c.emit(n.sub[0]) }, func() { c.emit(n.sub[1]) }
	var test int
	switch n.cond {
	case condAssert:
		if n.sub[2].negate {
			c.assertion(n.sub[2], no, yes)
		} else {
			c.assertion(n.sub[2], yes, no)
		}
		return
	case condDefine:
		skip := c.add(inst{op: opJump})
		yes()
		c.prog[skip].x = c.here()
		return
	case condGroup:
		test = c.add(inst{op: opIfGroup, x: n.n})
	case condRecursion:
		test = c.add(inst{op: opIfInRec, x: n.n})
	}
	yes()
	end := c.add(inst{op: opJump})
	c.prog[test].y = c.here()
	no()
	c.prog[end].x = c.here()
}

func (c *compiler) repeat(n *node) {
	item := n.sub[0]
	switch item.kind {
	case nLiteral:
		c.add(inst{op: opRepeat, r: item.r, fold: item.fold, min: n.min, max: n.max, mode: n.mode})
		return
	case nClass:
		c.add(inst{op: opRepeat, set: item.set, fold: item.fold, min: n.min, max: n.max, mode: n.mode})
		return
	}
	if n.mode == possessive {
		c.add(inst{op: opEnter})
		defer c.add(inst{op: opCut})
	}
	if n.max == 0 {
		// The group is still there to be called.
		skip := c.add(inst{op: opJump})
		c.emit(item)
		c.prog[skip].x = c.here()
		return
	}
	for range n.min {
		c.emit(item)
	}
	// choose sets a split to prefer another round or to leave.
	choose := func(split, round, leave int) {
		if n.mode == lazy {
			round, leave = leave, round
		}
		c.prog[split].x, c.prog[split].y = round, leave
	}
	if n.max < 0 {
		reg := c.register()
		split := c.add(inst{op: opSplit})
		c.add(inst{op: opSave, x: reg})
		c.emit(item)
		// A round that consumed nothing ends the loop.
		progress := c.add(inst{op: opProgress, x: reg})
		c.add(inst{op: opJump, x: split})
		c.prog[progress].y = c.here()
		choose(split, split+1, c.here())
		return
	}
	var splits []int
	for range n.max - n.min {
		split := c.add(inst{op: opSplit})
		splits = append(splits, split)
		c.emit(item)
	}
	for _, s := range splits {
		choose(s, s+1, c.here())
	}
}

// maxBehind is the longest a lookbehind of varying length may look back, as
// PCRE2 allows by default.
const maxBehind = 255

// lengths returns the least and the most characters a match of n has, when
// there is a most.
func lengths(n *node) (lo, hi int, ok bool) {
	if n == nil {
		return 0, 0, true
	}
	switch n.kind {
	case nLiteral, nClass:
		return 1, 1, true
	case nNewline:
		return 1, 2, true
	case nAssert, nLook, nFail:
		return 0, 0, true
	case nConcat, nCapture, nAtomic:
		for _, s := range n.sub {
			l, h, ok := lengths(s)
			if !ok {
				return 0, 0, false
			}
			lo, hi = lo+l, hi+h
			if hi > maxRepeat {
				return 0, 0, false
			}
		}
		return lo, hi, true
	case nAlternate:
		for i, s := range n.sub {
			l, h, ok := lengths(s)
			if !ok {
				return 0, 0, false
			}
			if i == 0 {
				lo = l
			}
			lo, hi = min(lo, l), max(hi, h)
		}
		return lo, hi, true
	case nRepeat:
		l, h, ok := lengths(n.sub[0])
		if !ok || n.max < 0 || h*n.max > maxRepeat {
			return 0, 0, false
		}
		return l * n.min, h * n.max, true
	}
	return 0, 0, false
}
