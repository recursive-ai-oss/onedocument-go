package calc

import (
	"errors"
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/internal/funcclass"
)

// ArgKind says how a function wants one of its arguments.
type ArgKind uint8

// The argument kinds.
const (
	// ArgScalar wants one value. A reference to one cell is read. An array or
	// a larger range makes the call lift: the function runs once per element
	// and the results form an array.
	ArgScalar ArgKind = iota
	// ArgArray wants the values as they are: references are read into an
	// array and a scalar stays a scalar.
	ArgArray
	// ArgAny passes the argument as evaluated, so that a reference stays a
	// reference. Use it to read large ranges with [Call.Each], or when the
	// shape or position matters.
	ArgAny
)

// Function is a worksheet function.
type Function struct {
	// Name is matched without regard to case and without file prefixes.
	Name string
	// MinArgs and MaxArgs bound the number of arguments; a negative MaxArgs
	// means no upper bound. A call outside the bounds is #VALUE!.
	MinArgs, MaxArgs int
	// Params gives the kind of each argument. The last Repeat kinds repeat
	// for further arguments. With no Params every argument is ArgScalar.
	Params []ArgKind
	// Repeat is how many trailing Params repeat together, 1 when zero. It is
	// 2 for functions that take pairs.
	Repeat int
	// Volatile marks functions such as NOW whose result changes without their
	// arguments changing.
	Volatile bool
	// HandlesErrors lets error values reach the function. Otherwise the first
	// error in an ArgScalar or ArgArray argument, from the left, is the
	// result and the function is not called; when the call lifts over an array,
	// this holds element by element. ArgAny arguments are never checked.
	HandlesErrors bool
	// Eval computes the function. Omitted arguments are blank values for which
	// [Value.IsMissing] is true. The slice is only valid during the call. The
	// result may be a scalar, an array, a reference or a lambda.
	Eval func(c *Call, args []Value) Value
	// Lazy, when set instead of Eval, receives the unevaluated arguments and
	// evaluates those it needs with [Call.Eval], as IF does.
	Lazy func(c *Call, args []Node) Value

	// params says which arguments of a built-in function a formula with
	// implicit intersection takes as arrays.
	params funcclass.Intersections
}

func (f *Function) kind(i int) ArgKind {
	n := len(f.Params)
	if n == 0 {
		return ArgScalar
	}
	if i < n {
		return f.Params[i]
	}
	rep := min(max(f.Repeat, 1), n)
	return f.Params[n-rep+(i-n)%rep]
}

func (f *Function) accepts(n int) bool {
	return n >= f.MinArgs && (f.MaxArgs < 0 || n <= f.MaxArgs)
}

// builtins holds the functions of the package. Each source file of functions
// adds its own from an init function, and nothing changes the map afterwards.
var builtins = map[string]*Function{}

func register(functions ...Function) {
	for _, f := range functions {
		name := strings.ToUpper(f.Name)
		if _, dup := builtins[name]; dup || (f.Eval == nil) == (f.Lazy == nil) {
			panic("calc: bad registration of " + name)
		}
		f.Name = name
		f.params = funcclass.UnderIntersection(name)
		builtins[name] = &f
	}
}

// Registry is a set of functions: the built-in ones plus those added by the
// caller. It is safe for concurrent use once no more functions are being
// added.
type Registry struct {
	custom map[string]*Function
}

// NewRegistry returns a registry holding the built-in functions.
func NewRegistry() *Registry { return &Registry{} }

// Register adds functions. A function with the name of a built-in one
// replaces it in this registry. It returns an error when a function has no
// name, or not exactly one of Eval and Lazy, and then adds nothing.
func (r *Registry) Register(functions ...Function) error {
	for _, f := range functions {
		if f.Name == "" || (f.Eval == nil) == (f.Lazy == nil) {
			return errors.New("calc: a function needs a name and one of Eval and Lazy")
		}
	}
	if r.custom == nil {
		r.custom = map[string]*Function{}
	}
	for _, f := range functions {
		f.Name = strings.ToUpper(f.Name)
		f.Params = slices.Clone(f.Params)
		r.custom[f.Name] = &f
	}
	return nil
}

// Lookup returns the function of that name. A nil registry holds the
// built-in functions. The result must not be changed.
func (r *Registry) Lookup(name string) (*Function, bool) {
	upper := strings.ToUpper(name)
	if r != nil {
		if f, ok := r.custom[upper]; ok {
			return f, true
		}
	}
	f, ok := builtins[upper]
	return f, ok
}

// Names returns the names of all functions in alphabetical order.
func (r *Registry) Names() []string {
	var names []string
	for n := range builtins {
		names = append(names, n)
	}
	if r != nil {
		for n := range r.custom {
			if builtins[n] == nil {
				names = append(names, n)
			}
		}
	}
	slices.Sort(names)
	return names
}

// IsVolatile reports whether the formula calls a volatile function directly.
// Names it uses are not followed.
func (r *Registry) IsVolatile(f *Formula) bool {
	volatile := false
	Walk(f.Root, func(n Node) bool {
		if c, ok := n.(*CallNode); ok {
			if fn, ok := r.Lookup(c.Name); ok && fn.Volatile {
				volatile = true
			}
		}
		return !volatile
	})
	return volatile
}
