package template

import (
	"slices"
	"strings"
)

// fields collects the paths the trees read, from the root of the data.
type fields struct {
	seen map[string]bool
}

type binding struct {
	name   string
	source []string // nil when the loop goes over a formula's result
	parent *binding
}

func (f *fields) add(e *expr, env *binding) {
	if e == nil {
		return
	}
	for _, a := range e.link {
		f.add(a, env)
	}
	if e.path != nil {
		f.path(e.path, env)
	}
	for _, ref := range e.refs {
		f.path(ref.parts, env)
	}
}

// resolve turns a path into one from the root, and reports false when it has
// none.
func resolve(parts []string, env *binding) ([]string, bool) {
	for ; env != nil; env = env.parent {
		if strings.EqualFold(env.name, parts[0]) {
			if env.source == nil {
				return nil, false
			}
			return append(slices.Clone(env.source), parts[1:]...), true
		}
	}
	return parts, !strings.EqualFold(parts[0], "loop")
}

func (f *fields) path(parts []string, env *binding) {
	if p, ok := resolve(parts, env); ok {
		f.seen[strings.Join(p, ".")] = true
	}
}

// walk reads the tags of the units below n in order.
func (f *fields) walk(n *node, env **binding, open *[]*binding) {
	for _, k := range n.kids {
		f.walk(k, env, open)
	}
	for i := range n.tokens {
		t := &n.tokens[i]
		switch t.kind {
		case tokObject:
			for _, sub := range n.segments[t.seg].subs {
				f.walk(sub, env, open)
			}
		case tokOutput:
			f.add(t.expr, *env)
		case tokTag:
			f.add(t.expr, *env)
			switch t.name {
			case "for":
				*open = append(*open, *env)
				b := &binding{name: "", parent: *env}
				if t.block != nil {
					b.name = t.block.variable
				}
				if t.expr != nil && t.expr.path != nil {
					if p, ok := resolve(t.expr.path, *env); ok {
						b.source = p
					}
				}
				*env = b
			case "endfor":
				if last := len(*open) - 1; last >= 0 {
					*env, *open = (*open)[last], (*open)[:last]
				}
			}
		}
	}
}
