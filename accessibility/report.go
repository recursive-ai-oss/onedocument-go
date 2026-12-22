package accessibility

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// Location says where a finding is. Only the fields that suit the kind of file
// are set; a finding about the whole file has none.
type Location struct {
	// Story is "body", "header", "footer", "footnote" or "endnote".
	Story string
	// Paragraph and Table count from 1 through the story in document order,
	// those in table cells included. Text in a text box has the number of the
	// paragraph that holds the box.
	Paragraph, Table int
	// Sheet is the name of the sheet and Range an A1 reference in it.
	Sheet, Range string
	// Slide counts from 1.
	Slide int
	// ShapeID is the id of a drawing object on a sheet or slide.
	ShapeID int
	// Section is the name of a section of a presentation.
	Section string
}

// String describes the location in words, such as "header, paragraph 2".
func (l Location) String() string {
	var out []string
	add := func(name string, n int) {
		if n > 0 {
			out = append(out, name+" "+strconv.Itoa(n))
		}
	}
	if l.Story != "" && l.Story != "body" {
		out = append(out, l.Story)
	}
	if l.Sheet != "" {
		out = append(out, "sheet "+strconv.Quote(l.Sheet))
	}
	if l.Range != "" {
		out = append(out, l.Range)
	}
	add("slide", l.Slide)
	add("table", l.Table)
	add("paragraph", l.Paragraph)
	add("shape", l.ShapeID)
	if l.Section != "" {
		out = append(out, "section "+strconv.Quote(l.Section))
	}
	if len(out) == 0 {
		return "the file"
	}
	return strings.Join(out, ", ")
}

// Finding is one breach of a rule.
type Finding struct {
	Rule     Rule
	Severity Severity
	Location Location
	// Object is the name of the object at fault, "" where it has none.
	Object string
	// Message says what is wrong.
	Message string

	fixes []fixer
}

// Skipped is a check that could not be made, or findings that were not kept.
type Skipped struct {
	Rule     Rule
	Location Location
	Reason   string
}

// Report is the result of a check.
type Report struct {
	// Findings are those about the whole file first, then the others in
	// document order.
	Findings []Finding
	Skipped  []Skipped
}

type config struct {
	only, except []Rule
	limit        int
}

// Option configures a check.
type Option interface{ apply(*config) }

type option func(*config)

func (o option) apply(c *config) { o(c) }

// Only checks the named rules and no others. The default is every rule.
func Only(rules ...Rule) Option {
	return option(func(c *config) { c.only = append(c.only, rules...) })
}

// Except leaves the named rules out.
func Except(rules ...Rule) Option {
	return option(func(c *config) { c.except = append(c.except, rules...) })
}

// MaxPerRule keeps at most n findings of each rule, and records in
// [Report.Skipped] that there were more. The default, and the meaning of n
// below 1, is 10,000.
func MaxPerRule(n int) Option { return option(func(c *config) { c.limit = n }) }

// checker collects the findings of one check.
type checker struct {
	ctx    context.Context
	cfg    config
	report Report
	counts map[Rule]int
	// about holds the findings about the whole file, which lead the report.
	about []Finding
}

func newChecker(ctx context.Context, opts []Option) *checker {
	c := &checker{ctx: ctx, counts: map[Rule]int{}}
	for _, o := range opts {
		o.apply(&c.cfg)
	}
	if c.cfg.limit < 1 {
		c.cfg.limit = 10_000
	}
	return c
}

func (c *checker) wants(r Rule) bool {
	return (len(c.cfg.only) == 0 || slices.Contains(c.cfg.only, r)) && !slices.Contains(c.cfg.except, r)
}

// admit reports whether one more finding of the rule is to be kept.
func (c *checker) admit(r Rule) bool {
	if !c.wants(r) {
		return false
	}
	c.counts[r]++
	if c.counts[r] == c.cfg.limit+1 {
		c.report.Skipped = append(c.report.Skipped, Skipped{Rule: r, Reason: "there are more findings than are kept"})
	}
	return c.counts[r] <= c.cfg.limit
}

func (c *checker) add(r Rule, at Location, object, message string, fixes ...fixer) {
	if c.admit(r) {
		c.report.Findings = append(c.report.Findings,
			Finding{Rule: r, Severity: severityOf(r), Location: at, Object: object, Message: message, fixes: fixes})
	}
}

func (c *checker) addAbout(r Rule, message string, fixes ...fixer) {
	if c.admit(r) {
		c.about = append(c.about, Finding{Rule: r, Severity: severityOf(r), Message: message, fixes: fixes})
	}
}

func (c *checker) skip(r Rule, at Location, reason string) {
	if c.wants(r) && len(c.report.Skipped) < c.cfg.limit {
		c.report.Skipped = append(c.report.Skipped, Skipped{Rule: r, Location: at, Reason: reason})
	}
}

func (c *checker) done() (*Report, error) {
	if err := c.ctx.Err(); err != nil {
		return nil, err
	}
	c.report.Findings = append(c.about, c.report.Findings...)
	return &c.report, nil
}
