package pcre

import (
	"fmt"
	"unicode"
)

const (
	maxBacktrack = 1 << 19 // entries of the backtrack stack
	maxFrames    = 1 << 14 // subroutine calls made during one attempt
	maxCallDepth = 1000
)

type entryKind uint8

const (
	eChoice entryKind = iota // resume at pc with position a
	eState                   // state[a] = b
	eCall                    // top call frame = a
	eMark                    // a mark made by opEnter
	eGreedy                  // give back characters: now at a, down to b
	eLazy                    // take another character at a; b taken so far
	eBehind                  // start a lookbehind after a, up to b
)

type entry struct {
	kind entryKind
	pc   int
	a, b int
}

type frame struct {
	parent, depth int
	group, ret    int
	state         []int
}

// Matcher runs a pattern over one text. It keeps its stacks between searches
// and is not safe for concurrent use.
type Matcher struct {
	re     *Regexp
	text   []rune
	state  []int // group bounds, then registers
	stack  []entry
	marks  []int
	frames []frame
	top    int // innermost call frame, -1 for none
	// Steps is the work left. A search that would exceed it fails with
	// ErrLimit, and every search of the matcher draws on it.
	Steps int
}

// DefaultSteps is the work a matcher allows in addition to what a long text
// needs, the same order as PCRE2's default match limit.
const DefaultSteps = 10_000_000

// NewMatcher returns a matcher of re over text.
func (re *Regexp) NewMatcher(text []rune) *Matcher {
	return &Matcher{re: re, text: text, state: make([]int, re.nstate), Steps: DefaultSteps + 16*len(text)}
}

// Find searches from the character offset start and returns the bounds of
// the match and of each group as pairs of offsets, -1 for a group that did not
// match, or nil when there is no match. With retry set, the search follows an
// empty match at start and must not report it again.
func (m *Matcher) Find(start int, retry bool) ([]int, error) {
	for at := start; at <= len(m.text); at++ {
		if m.re.literal >= 0 {
			for at < len(m.text) && m.text[at] != m.re.literal {
				at++
				m.Steps--
			}
			if at == len(m.text) {
				break
			}
		}
		found, err := m.try(at, start, retry)
		if err != nil {
			return nil, err
		}
		if found {
			out := make([]int, 2*(m.re.groups+1))
			copy(out, m.state)
			for i := 0; i < len(out); i += 2 {
				if out[i] < 0 || out[i+1] < 0 {
					out[i], out[i+1] = -1, -1
				}
			}
			// \K inside a lookahead can leave the start after the end.
			out[0] = min(out[0], out[1])
			return out, nil
		}
	}
	return nil, nil
}

// All returns the successive matches as PCRE2's substitution finds them: after
// an empty match, a match that is not empty may start at the same place. It
// stops after limit matches.
func (m *Matcher) All(limit int) ([][]int, error) {
	var all [][]int
	start, retry := 0, false
	for start <= len(m.text) && len(all) < limit {
		found, err := m.Find(start, retry)
		if err != nil {
			return nil, err
		}
		if found == nil {
			break
		}
		// A search that may not repeat the empty match can still report one
		// further on.
		all = append(all, found)
		retry = found[0] == found[1]
		if found[1] < start || found[1] == start && !retry {
			break
		}
		start = found[1]
	}
	return all, nil
}

func (m *Matcher) set(i, v int) {
	if m.state[i] != v {
		m.stack = append(m.stack, entry{kind: eState, a: i, b: m.state[i]})
		m.state[i] = v
	}
}

func (m *Matcher) setTop(v int) {
	m.stack = append(m.stack, entry{kind: eCall, a: m.top})
	m.top = v
}

// cut removes the choices made since the last mark, keeping the entries that
// undo changes of state.
func (m *Matcher) cut() {
	at := m.marks[len(m.marks)-1]
	m.marks = m.marks[:len(m.marks)-1]
	keep := at
	for _, e := range m.stack[at+1:] {
		m.Steps--
		if e.kind == eState || e.kind == eCall {
			m.stack[keep] = e
			keep++
		}
	}
	m.stack = m.stack[:keep]
}

// one reports whether the single item of in matches at position i.
func (m *Matcher) one(in *inst, i int) bool {
	if i >= len(m.text) {
		return false
	}
	if in.set != nil {
		return in.set.has(m.text[i], in.fold)
	}
	return same(m.text[i], in.r, in.fold)
}

func same(a, b rune, fold bool) bool {
	if a == b {
		return true
	}
	if fold {
		for f := unicode.SimpleFold(a); f != a; f = unicode.SimpleFold(f) {
			if f == b {
				return true
			}
		}
	}
	return false
}

func (m *Matcher) holds(k assertKind, pos, start int) bool {
	n := len(m.text)
	switch k {
	case atStart:
		return pos == 0
	case atLineStart:
		return pos == 0 || pos < n && m.text[pos-1] == '\n'
	case atEnd:
		return pos == n || pos == n-1 && m.text[pos] == '\n'
	case atLineEnd:
		return pos == n || m.text[pos] == '\n'
	case atVeryEnd:
		return pos == n
	case atMatchStart:
		return pos == start
	}
	before := pos > 0 && isWord(m.text[pos-1])
	after := pos < n && isWord(m.text[pos])
	return (before != after) == (k == atWord)
}

// try attempts a match that begins at at.
func (m *Matcher) try(at, start int, retry bool) (bool, error) {
	for i := range m.state {
		m.state[i] = -1
	}
	m.state[0] = at
	m.Steps -= len(m.state) / 16
	m.stack, m.marks, m.frames, m.top = m.stack[:0], m.marks[:0], m.frames[:0], -1
	pc, pos := 0, at
	for {
		if m.Steps--; m.Steps < 0 {
			return false, fmt.Errorf("%w: too many matching steps", ErrLimit)
		}
		if len(m.stack) > maxBacktrack {
			return false, fmt.Errorf("%w: backtrack stack", ErrLimit)
		}
		in := &m.re.prog[pc]
		ok := true
		switch in.op {
		case opChar, opClass:
			if ok = m.one(in, pos); ok {
				pos++
				pc++
			}
		case opNewline:
			switch {
			case pos >= len(m.text):
				ok = false
			case m.text[pos] == '\r' && pos+1 < len(m.text) && m.text[pos+1] == '\n':
				pos += 2
				pc++
			default:
				switch m.text[pos] {
				case '\n', '\v', '\f', '\r', 0x85, 0x2028, 0x2029:
					pos++
					pc++
				default:
					ok = false
				}
			}
		case opAssert:
			ok = m.holds(in.assert, pos, start)
			pc++
		case opSplit:
			m.stack = append(m.stack, entry{kind: eChoice, pc: in.y, a: pos})
			pc = in.x
		case opJump:
			pc = in.x
		case opSave:
			m.set(in.x, pos)
			pc++
		case opGroup:
			m.set(2*in.x, m.state[in.y])
			m.set(2*in.x+1, pos)
			pc++
		case opRestore:
			pos = m.state[in.x]
			pc++
		case opProgress:
			if m.state[in.x] == pos {
				pc = in.y
			} else {
				pc++
			}
		case opEnter:
			m.marks = append(m.marks, len(m.stack))
			m.stack = append(m.stack, entry{kind: eMark})
			pc++
		case opCut:
			m.cut()
			pc++
		case opFail:
			ok = false
		case opBack:
			if ok = pos >= in.min; !ok {
				break
			}
			// The furthest start is tried first.
			from := max(pos-in.max, 0)
			if from < pos-in.min {
				m.stack = append(m.stack, entry{kind: eBehind, pc: pc + 1, a: from, b: pos - in.min})
			}
			pos = from
			pc++
		case opArrive:
			ok = pos == m.state[in.x]
			pc++
		case opRepeat:
			count, limit := 0, in.max
			if limit < 0 || in.mode == lazy {
				limit = len(m.text)
				if in.mode == lazy {
					limit = in.min
				}
			}
			for count < limit && m.one(in, pos+count) {
				count++
			}
			m.Steps -= count
			if ok = count >= in.min; !ok {
				break
			}
			switch {
			case in.mode == greedy && count > in.min:
				m.stack = append(m.stack, entry{kind: eGreedy, pc: pc + 1, a: pos + count, b: pos + in.min})
			case in.mode == lazy && (in.max < 0 || count < in.max):
				m.stack = append(m.stack, entry{kind: eLazy, pc: pc, a: pos + count, b: count})
			}
			pos += count
			pc++
		case opBackref:
			from, to := m.state[2*in.x], m.state[2*in.x+1]
			if ok = from >= 0 && to >= from && pos+to-from <= len(m.text); !ok {
				break
			}
			for i := from; i < to && ok; i++ {
				ok = same(m.text[i], m.text[pos], in.fold)
				pos++
			}
			m.Steps -= to - from
			pc++
		case opCall:
			depth := 0
			if m.top >= 0 {
				depth = m.frames[m.top].depth + 1
			}
			if depth >= maxCallDepth || len(m.frames) >= maxFrames {
				return false, fmt.Errorf("%w: recursion", ErrLimit)
			}
			m.Steps -= len(m.state)
			m.frames = append(m.frames, frame{parent: m.top, depth: depth, group: in.x, ret: pc + 1,
				state: append([]int(nil), m.state...)})
			m.setTop(len(m.frames) - 1)
			pc = in.y
		case opReturn:
			if m.top < 0 || m.frames[m.top].group != in.x {
				pc++
				break
			}
			f := m.frames[m.top]
			// Groups set inside a call are unset again after it. Slot 0, which
			// \K moves, stays.
			m.Steps -= len(f.state)
			for i := 1; i < len(f.state); i++ {
				m.set(i, f.state[i])
			}
			m.setTop(f.parent)
			pc = f.ret
		case opIfGroup:
			if m.state[2*in.x+1] >= 0 {
				pc++
			} else {
				pc = in.y
			}
		case opIfInRec:
			if m.top >= 0 && (in.x < 0 || m.frames[m.top].group == in.x) {
				pc++
			} else {
				pc = in.y
			}
		case opKeep:
			m.set(0, pos)
			pc++
		case opMatch:
			if retry && pos == start && at == start {
				ok = false
				break
			}
			m.state[1] = pos
			return true, nil
		}
		if ok {
			continue
		}
		// Backtrack to the latest choice.
		for resumed := false; !resumed; {
			if len(m.stack) == 0 {
				return false, nil
			}
			m.Steps--
			e := m.stack[len(m.stack)-1]
			m.stack = m.stack[:len(m.stack)-1]
			switch e.kind {
			case eChoice:
				pc, pos, resumed = e.pc, e.a, true
			case eState:
				m.state[e.a] = e.b
			case eCall:
				m.top = e.a
			case eMark:
				m.marks = m.marks[:len(m.marks)-1]
			case eBehind:
				e.a++
				if e.a < e.b {
					m.stack = append(m.stack, e)
				}
				pc, pos, resumed = e.pc, e.a, true
			case eGreedy:
				e.a--
				if e.a > e.b {
					m.stack = append(m.stack, e)
				}
				pc, pos, resumed = e.pc, e.a, true
			case eLazy:
				in := &m.re.prog[e.pc]
				if !m.one(in, e.a) {
					break
				}
				e.a, e.b = e.a+1, e.b+1
				if in.max < 0 || e.b < in.max {
					m.stack = append(m.stack, e)
				}
				pc, pos, resumed = e.pc+1, e.a, true
			}
		}
	}
}
