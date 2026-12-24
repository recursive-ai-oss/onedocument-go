package template

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/calc"
	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
)

// Limits bounds what parsing and rendering may do. A field that is zero or
// less takes its default. Going over one fails with an error matching
// [diag.ErrLimit].
type Limits struct {
	// MaxRows is the longest sequence of data that is read. A longer one is
	// refused, never cut. The default is 1,048,576.
	MaxRows int
	// MaxIterations is the number of loop iterations in one rendering, all
	// loops together. The default is 1,000,000.
	MaxIterations int
	// MaxSteps bounds the work of all the expressions of one rendering
	// together, counted as [calc.WithMaxSteps] counts it: a short expression
	// over long data, repeated by a loop, takes much of it. A member collected
	// from a collection counts as 8. The default is 1,000,000,000.
	MaxSteps int
	// MaxBlockDepth bounds nested blocks and includes together. The default
	// is 64.
	MaxBlockDepth int
	// MaxOutputCharacters bounds the text one rendering writes. The default
	// is 64 Mi.
	MaxOutputCharacters int
	// MaxOutputSize bounds, in bytes, the markup one rendering repeats or
	// writes, so that a loop over a large block stops; every piece of
	// text in a paragraph counts for 64 of them besides. The default is
	// 256 MiB.
	MaxOutputSize int64
	// File bounds the reading of the template file and of its formulas.
	File diag.Limits
}

func (l Limits) withDefaults() Limits {
	def := func(p *int, d int) {
		if *p <= 0 {
			*p = d
		}
	}
	def(&l.MaxRows, 1<<20)
	def(&l.MaxIterations, 1_000_000)
	def(&l.MaxSteps, 1_000_000_000)
	def(&l.MaxBlockDepth, 64)
	def(&l.MaxOutputCharacters, 64<<20)
	if l.MaxOutputSize <= 0 {
		l.MaxOutputSize = 256 << 20
	}
	l.File = l.File.WithDefaults()
	return l
}

// Delimiters are the six strings that open and close tags.
type Delimiters struct {
	ExpressionOpen, ExpressionClose string // {{ }}
	BlockOpen, BlockClose           string // {% %}
	CommentOpen, CommentClose       string // {# #}
}

var defaultDelimiters = Delimiters{"{{", "}}", "{%", "%}", "{#", "#}"}

// valid reports whether no delimiter is empty and no opener begins another.
func (d Delimiters) valid() bool {
	open := []string{d.ExpressionOpen, d.BlockOpen, d.CommentOpen}
	if slices.Contains(open, "") || d.ExpressionClose == "" || d.BlockClose == "" || d.CommentClose == "" {
		return false
	}
	for i, a := range open {
		for j, b := range open {
			if i != j && strings.HasPrefix(a, b) {
				return false
			}
		}
		if !utf8.ValidString(a) {
			return false
		}
	}
	return true
}

// Includes finds the templates that {% include 'name' %} names. It must be
// safe for concurrent use when the template is.
type Includes interface {
	// Include returns the text of the template of that name, one paragraph to
	// a line, and false when there is none.
	Include(name string) (text string, ok bool)
}

// IncludeMap is [Includes] over a map from name to text.
type IncludeMap map[string]string

// Include returns the text under name.
func (m IncludeMap) Include(name string) (string, bool) {
	s, ok := m[name]
	return s, ok
}

// Option configures a template.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

type config struct {
	lim        Limits
	strict     bool
	includes   Includes
	functions  *calc.Registry
	delimiters Delimiters
	clock      func() time.Time
	seed       uint64
	output     format.Format
	recalc     bool
}

// WithLimits changes the limits.
func WithLimits(l Limits) Option { return option(func(c *config) { c.lim = l }) }

// Strict makes rendering fail on the first missing data, expression error,
// loop over a single value or include that cannot be found. By default these
// are reported in the [Report] and rendering goes on.
func Strict() Option { return option(func(c *config) { c.strict = true }) }

// WithIncludes sets where included templates come from. By default include
// reads nothing and is reported.
func WithIncludes(i Includes) Option { return option(func(c *config) { c.includes = i }) }

// WithFunctions lets expressions call the functions of r, which holds those
// of package calc and the ones registered with it. No function may be added to
// r while the template is in use. The default, and a nil r, is the functions of
// package calc.
func WithFunctions(r *calc.Registry) Option { return option(func(c *config) { c.functions = r }) }

// WithDelimiters changes the delimiters. None may be empty, and no opening one
// may begin another.
func WithDelimiters(d Delimiters) Option { return option(func(c *config) { c.delimiters = d }) }

// WithClock sets the time TODAY and NOW see. The default is time.Now, so a
// template that calls them renders differently from one day to another.
func WithClock(now func() time.Time) Option { return option(func(c *config) { c.clock = now }) }

// WithRandomSeed chooses the numbers RAND and its relatives give. The default is 0.
func WithRandomSeed(seed uint64) Option { return option(func(c *config) { c.seed = seed }) }

// WithOutputFormat saves in another format of the template's family than the
// template's own, such as [format.DOCX] for a DOTX template.
func WithOutputFormat(f format.Format) Option { return option(func(c *config) { c.output = f }) }

// Recalculate calculates a rendered workbook, so that the file holds the
// results of its formulas. Without it a workbook asks the application that
// opens it to calculate. A workbook set to manual calculation is always
// calculated, so that it does not show what the template held. It changes
// nothing for other documents.
func Recalculate() Option { return option(func(c *config) { c.recalc = true }) }
