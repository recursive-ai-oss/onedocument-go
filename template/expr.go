package template

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"recursiveai.org/go/onedocument/calc"
)

// reference is one place where an expression reads the data.
type reference struct {
	parts []string
	// handled means the formula deals with the data being absent, as in
	// IFERROR(x, y): it is an error value there and is not reported. tolerated
	// means absent data is blank and not reported, as for ISBLANK.
	handled, tolerated bool
}

// expr is a compiled expression.
type expr struct {
	path     []string // set when the expression is just a name or dotted path
	f        *calc.Formula
	refs     []reference
	link     []*expr // the arguments of link(url, text)
	unknown  []string
	volatile bool
}

// compiler turns the text of expressions into expr.
type compiler struct {
	cfg      *config
	registry *calc.Registry
}

// plainPath splits a name or dotted path, and returns nil for anything else.
func plainPath(s string) []string {
	parts := strings.Split(s, ".")
	for _, p := range parts {
		if p == "" {
			return nil
		}
		for i, r := range p {
			if r != '_' && !unicode.IsLetter(r) && (i == 0 || !unicode.IsDigit(r)) {
				return nil
			}
		}
	}
	if len(parts) == 1 && (strings.EqualFold(s, "TRUE") || strings.EqualFold(s, "FALSE")) {
		return nil
	}
	return parts
}

// compile parses src, which has no white space around it. link allows
// link(url, text) at the root.
func (c *compiler) compile(src string, link bool) (*expr, error) {
	if p := plainPath(src); p != nil {
		return &expr{path: p}, nil
	}
	f, err := calc.Parse(src, calc.WithTemplates(), calc.WithMaxLength(c.cfg.lim.File.MaxFormulaLength),
		calc.WithMaxDepth(c.cfg.lim.File.MaxFormulaDepth))
	if err != nil {
		var le *calc.LimitError
		if errors.As(err, &le) {
			return nil, limitError("MaxFormulaLength", int64(c.cfg.lim.File.MaxFormulaLength))
		}
		return nil, err
	}
	if call, ok := f.Root.(*calc.CallNode); ok && link && strings.EqualFold(call.Name, "link") &&
		len(call.Args) >= 1 && len(call.Args) <= 2 {
		if _, custom := c.registry.Lookup("link"); !custom {
			e := &expr{}
			for _, a := range call.Args {
				pos := a.Position()
				if pos.Start < 0 || pos.End > len(src) || pos.Start >= pos.End {
					return nil, errors.New("link needs its arguments")
				}
				sub, err := c.compile(strings.TrimSpace(src[pos.Start:pos.End]), false)
				if err != nil {
					return nil, err
				}
				e.link = append(e.link, sub)
				e.unknown = append(e.unknown, sub.unknown...)
			}
			return e, nil
		}
	}
	e := &expr{}
	r := &rewriter{c: c, e: e, src: src}
	f.Root = r.node(f.Root, nil, reference{})
	e.f = f
	e.volatile = c.registry.IsVolatile(f)
	return e, nil
}

// rewriter replaces every read of a variable by a path that names its place in
// expr.refs, so that one mechanism serves names, dotted paths and names that
// look like cells.
type rewriter struct {
	c   *compiler
	e   *expr
	src string
}

func (r *rewriter) read(pos calc.Pos, parts []string, mode reference) calc.Node {
	mode.parts = parts
	r.e.refs = append(r.e.refs, mode)
	return &calc.PathNode{Pos: pos, Parts: []string{strconv.Itoa(len(r.e.refs) - 1)}}
}

// higherOrder are the functions whose arguments may name a function.
var higherOrder = []string{"MAP", "REDUCE", "SCAN", "BYROW", "BYCOL", "MAKEARRAY", "GROUPBY", "PIVOTBY"}

func bareName(s string) string {
	s = strings.ToUpper(s)
	if i := strings.LastIndexByte(s, '.'); i >= 0 && strings.HasPrefix(s, "_XL") {
		return s[i+1:]
	}
	return s
}

// node rewrites a subtree. bound holds the names LET and LAMBDA define there.
func (r *rewriter) node(n calc.Node, bound []string, mode reference) calc.Node {
	isBound := func(name string) bool {
		return slices.ContainsFunc(bound, func(b string) bool { return strings.EqualFold(b, name) })
	}
	switch n := n.(type) {
	case *calc.NameNode:
		if !n.Sheet.IsZero() || isBound(n.Name) {
			return n
		}
		return r.read(n.Pos, []string{n.Name}, mode)
	case *calc.PathNode:
		if isBound(n.Parts[0]) {
			return n
		}
		return r.read(n.Pos, n.Parts, mode)
	case *calc.RefNode:
		// There is no grid: a name such as rev7 is a variable, and a range
		// refers to nothing.
		if n.Sheet.IsZero() && n.Shape == calc.RefCell && n.Start >= 0 && n.End <= len(r.src) && n.Start < n.End {
			if p := plainPath(r.src[n.Start:n.End]); p != nil {
				return r.read(n.Pos, p, mode)
			}
		}
		return &calc.ErrorLit{Pos: n.Pos, Code: calc.ErrorRef}
	case *calc.TableNode:
		return &calc.ErrorLit{Pos: n.Pos, Code: calc.ErrorRef}
	case *calc.ParenNode:
		m := *n
		m.X = r.node(n.X, bound, mode)
		return &m
	case *calc.UnaryNode:
		m := *n
		m.X = r.node(n.X, bound, mode)
		return &m
	case *calc.BinaryNode:
		m := *n
		m.X = r.node(n.X, bound, mode)
		m.Y = r.node(n.Y, bound, mode)
		return &m
	case *calc.InvokeNode:
		m := *n
		m.Fn = r.node(n.Fn, bound, mode)
		m.Args = make([]calc.Node, len(n.Args))
		for i, a := range n.Args {
			m.Args[i] = r.node(a, bound, mode)
		}
		return &m
	case *calc.CallNode:
		return r.call(n, bound, mode, isBound)
	}
	return n
}

func (r *rewriter) call(n *calc.CallNode, bound []string, mode reference, isBound func(string) bool) calc.Node {
	name := bareName(n.Name)
	m := *n
	m.Args = make([]calc.Node, len(n.Args))
	if _, ok := r.c.registry.Lookup(name); !ok && !isBound(name) {
		r.e.unknown = append(r.e.unknown, n.Name)
	}
	for i, a := range n.Args {
		am := mode
		switch name {
		case "LET":
			if i%2 == 0 && i < len(n.Args)-1 {
				if v, ok := a.(*calc.NameNode); ok {
					m.Args[i] = a
					bound = append(bound, v.Name)
					continue
				}
			}
		case "LAMBDA":
			if i < len(n.Args)-1 {
				if v, ok := a.(*calc.NameNode); ok {
					m.Args[i] = a
					bound = append(bound, v.Name)
					continue
				}
			}
		case "IFERROR", "IFNA":
			if i == 0 {
				am.handled = true
			}
		case "ISERROR", "ISERR", "ISNA", "ERROR.TYPE":
			am.handled = true
		case "ISBLANK":
			am.tolerated = true
		}
		if v, ok := a.(*calc.NameNode); ok && !isBound(v.Name) && slices.Contains(higherOrder, name) {
			if _, fn := r.c.registry.Lookup(v.Name); fn {
				m.Args[i] = a
				continue
			}
		}
		m.Args[i] = r.node(a, bound, am)
	}
	return &m
}

// outcome is what evaluating an expression gave.
type outcome struct {
	v value
	// result is the formula's own result, set when the expression is one.
	result  calc.Value
	formula bool
	missing []string // paths the data does not have
}

// resolver gives a formula the data.
type resolver struct {
	r   *run
	e   *expr
	env *scope
	out *outcome
}

func (resolver) Cell(calc.Cell) calc.Value                        { return calc.Value{} }
func (resolver) Cells(calc.Area, func(int, int, calc.Value) bool) {}

// Path implements calc.PathResolver for the paths the rewriter made.
func (res resolver) Path(_ calc.Cell, parts []string) (calc.Value, bool) {
	i, err := strconv.Atoi(parts[0])
	if err != nil || i < 0 || i >= len(res.e.refs) {
		return calc.Value{}, false
	}
	ref := res.e.refs[i]
	v, ok := res.r.lookup(res.env, ref.parts)
	if !ok {
		if ref.handled {
			return calc.ErrorValue(calc.ErrorNA), true
		}
		if !ref.tolerated {
			res.out.miss(ref.parts)
		}
		return calc.Value{}, true
	}
	cv, fits := v.formulaValue(calc.DefaultMaxArrayCells)
	if !fits {
		res.r.fail(limitError("cells in an array", calc.DefaultMaxArrayCells))
	}
	return cv, true
}

func (o *outcome) miss(parts []string) {
	p := strings.Join(parts, ".")
	if !slices.Contains(o.missing, p) {
		o.missing = append(o.missing, p)
	}
}

// eval evaluates an expression that is not a link.
func (r *run) eval(e *expr, env *scope) outcome {
	var out outcome
	// A member of every item of a collection is collected anew each time, which
	// costs more than a step of a formula.
	r.steps += 8 * r.data.lifted
	r.data.lifted = 0
	if r.steps >= r.t.cfg.lim.MaxSteps {
		r.fail(limitError("MaxSteps", int64(r.t.cfg.lim.MaxSteps)))
		return out
	}
	if e.path != nil {
		v, ok := r.lookup(env, e.path)
		if !ok {
			out.miss(e.path)
		}
		out.v = v
		return out
	}
	opts := []calc.EvalOption{calc.WithFunctions(r.t.registry),
		calc.WithMaxRecursion(r.t.cfg.lim.File.Recursion(calc.DefaultMaxRecursion))}
	if r.t.cfg.clock != nil {
		opts = append(opts, calc.WithClock(r.t.cfg.clock))
	}
	seed := r.t.cfg.seed
	if e.volatile {
		// Each evaluation draws different numbers, the same from one
		// rendering to the next.
		r.draws++
		seed += r.draws * 0x9e3779b97f4a7c15
	}
	// An evaluation has what the rendering has left, up to the bound on one.
	left := r.t.cfg.lim.MaxSteps - r.steps
	opts = append(opts, calc.WithRandomSeed(seed), calc.WithStepCounter(&r.steps),
		calc.WithMaxSteps(min(left, calc.DefaultMaxSteps)))
	result, err := calc.NewEvaluator(resolver{r, e, env, &out}, opts...).Eval(r.ctx, e.f, calc.Cell{})
	if err != nil {
		var le *calc.LimitError
		if errors.As(err, &le) {
			err = limitError("formula evaluation", 0)
			if r.steps > r.t.cfg.lim.MaxSteps {
				err = limitError("MaxSteps", int64(r.t.cfg.lim.MaxSteps))
			}
			if ctxErr := context.Cause(r.ctx); ctxErr != nil {
				err = ctxErr
			}
		}
		r.fail(err)
	}
	out.result, out.formula = result, true
	out.v = fromFormula(result)
	return out
}

// errorIn returns the first error value of a result.
func errorIn(v calc.Value) (calc.ErrorCode, bool) {
	switch v.Kind() {
	case calc.KindError:
		_, code := calc.ToText(v)
		return code, true
	case calc.KindArray:
		a := v.Array()
		for i := range a.Rows() {
			for j := range a.Columns() {
				if a.At(i, j).Kind() == calc.KindError {
					return errorIn(a.At(i, j))
				}
			}
		}
	}
	return 0, false
}
