package rtf

import (
	"bytes"
	"context"
	"io"
	"iter"

	"recursiveai.org/go/onedocument/internal/atomicfile"

	"recursiveai.org/go/onedocument/diag"
)

// Node is a token, or a group when Group is not nil.
type Node struct {
	Token Token
	Group *Group
}

// Group is what a pair of braces encloses.
type Group struct {
	// Nodes are the tokens and groups between the braces, in order.
	Nodes []Node
	// Offset is where the group's "{" is in the input.
	Offset int
	// Unclosed is set when the input ended before the "}".
	Unclosed bool
}

// Destination returns the name of the destination a group opens: its first
// control word, which may follow \* (RTF 1.9.1, "Destinations"). starred
// reports the \*, which tells a reader to skip a destination it does not know.
// The name is empty when the group does not start with a control word.
func (g *Group) Destination() (name string, starred bool) {
	i := 0
	skip := func() {
		for i < len(g.Nodes) && g.Nodes[i].Group == nil && g.Nodes[i].Token.Kind == Text && isBlank(g.Nodes[i].Token.Data) {
			i++
		}
	}
	skip()
	if i < len(g.Nodes) && g.Nodes[i].Group == nil && g.Nodes[i].Token.Kind == ControlSymbol && g.Nodes[i].Token.Name == "*" {
		starred = true
		i++
		skip()
	}
	if i < len(g.Nodes) && g.Nodes[i].Group == nil {
		switch t := g.Nodes[i].Token; t.Kind {
		case ControlWord:
			return t.Name, starred
		}
	}
	return "", starred
}

func isBlank(b []byte) bool {
	for _, c := range b {
		if c != '\r' && c != '\n' {
			return false
		}
	}
	return true
}

// Source returns the bytes of the group, brace to brace, as its nodes are now.
func (g *Group) Source() []byte {
	var b bytes.Buffer
	g.write(&b)
	return b.Bytes()
}

func (g *Group) write(b *bytes.Buffer) {
	b.WriteByte('{')
	writeNodes(b, g.Nodes)
	if !g.Unclosed {
		b.WriteByte('}')
	}
}

func writeNodes(b *bytes.Buffer, nodes []Node) {
	for i := range nodes {
		if g := nodes[i].Group; g != nil {
			g.write(b)
		} else {
			b.Write(nodes[i].Token.Raw)
		}
	}
}

// File is the tree of an RTF file. It shares memory with the input.
//
// The tree is edited by changing the Nodes of the file and of its groups: a
// node is written as its Token's Raw bytes, or as its Group. New nodes come
// from parsing what a [Writer] wrote.
type File struct {
	// Nodes are the top level: the document group and whatever stands around
	// it.
	Nodes   []Node
	defects []diag.Defect
}

// Defects returns what was wrong with the input.
func (f *File) Defects() []diag.Defect { return f.defects }

// Root returns the document group, or nil when there is none.
func (f *File) Root() *Group {
	for _, n := range f.Nodes {
		if n.Group != nil {
			return n.Group
		}
	}
	return nil
}

// Groups iterates over every group of the file in document order, outer groups
// first.
func (f *File) Groups() iter.Seq[*Group] {
	return func(yield func(*Group) bool) {
		stack := [][]Node{f.Nodes}
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			if len(*top) == 0 {
				stack = stack[:len(stack)-1]
				continue
			}
			n := (*top)[0]
			*top = (*top)[1:]
			if n.Group != nil {
				if !yield(n.Group) {
					return
				}
				stack = append(stack, n.Group.Nodes)
			}
		}
	}
}

// Bytes returns the file as its nodes are now: the input, when none was
// changed.
func (f *File) Bytes() []byte {
	var b bytes.Buffer
	writeNodes(&b, f.Nodes)
	return b.Bytes()
}

// WriteTo writes [File.Bytes] to w.
func (f *File) WriteTo(w io.Writer) (int64, error) {
	return f.writeTo(w)
}

// WriteToContext is [File.WriteTo], abandoned with the error of ctx when ctx is
// done. What w has been given by then is incomplete.
func (f *File) WriteToContext(ctx context.Context, w io.Writer) (int64, error) {
	n, err := f.writeTo(atomicfile.Writer(ctx, w))
	if e := ctx.Err(); e != nil {
		err = e
	}
	return n, err
}

func (f *File) writeTo(w io.Writer) (int64, error) {
	n, err := w.Write(f.Bytes())
	return int64(n), err
}

// IsRTF reports whether data starts as an RTF file does, with "{\rtf".
func IsRTF(data []byte) bool { return bytes.HasPrefix(data, []byte(`{\rtf`)) }

// Parse reads data into its tree. Input that is not RTF fails with an error
// matching [diag.ErrFormat], and input over a limit with one matching
// [diag.ErrLimit]; other damage is read as far as it can be and listed by
// [File.Defects]. data must not be changed while the File is in use.
func Parse(data []byte, opts ...Option) (*File, error) {
	c := newConfig(opts)
	if int64(len(data)) > c.lim.MaxPartSize {
		return nil, &diag.LimitError{Limit: "MaxPartSize", Max: c.lim.MaxPartSize}
	}
	if !IsRTF(data) {
		return nil, diag.NewError(diag.ErrFormat, "rtf.not-rtf", diag.At("", 0), `the input does not start with {\rtf`)
	}
	s := NewScanner(data, opts...)
	f := &File{}
	type open struct {
		g     *Group
		outer []Node
	}
	var stack []open
	var nodes []Node
	for count := 0; ; count++ {
		t, ok := s.Next()
		if !ok {
			break
		}
		if count >= c.lim.MaxXMLNodes {
			return nil, &diag.LimitError{Limit: "MaxXMLNodes", Max: int64(c.lim.MaxXMLNodes), Location: diag.At("", int64(t.Offset))}
		}
		switch {
		case t.Kind == GroupStart:
			stack = append(stack, open{&Group{Offset: t.Offset}, nodes})
			nodes = nil
		case t.Kind == GroupEnd && len(stack) > 0:
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			o.g.Nodes = nodes
			nodes = append(o.outer, Node{Group: o.g})
		default:
			nodes = append(nodes, Node{Token: t})
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	if len(stack) > 0 {
		s.defect("rtf.unclosed-group", stack[len(stack)-1].g.Offset, "the input ends inside a group")
	}
	for len(stack) > 0 {
		o := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		o.g.Nodes, o.g.Unclosed = nodes, true
		nodes = append(o.outer, Node{Group: o.g})
	}
	f.Nodes, f.defects = nodes, s.Defects()
	return f, nil
}
