// Package redact takes content out of Word, Excel and PowerPoint documents.
//
// A [Plan] names what goes: text matched by literal or pattern, and regions
// such as paragraphs, cells, shapes or slides. The content is removed, not
// covered: with it go the cached values, comments, alternative text,
// properties, unused pictures and embedded files that hold it. [Redact] then
// takes the written file apart and searches it again with code that shares
// nothing with the removal, and only a file in which nothing was found, and
// all of which could be searched, is reported as verified.
//
// Parts nothing matched keep their bytes. Text inside the pixels of pictures
// is not read; redact a picture by region.
package redact

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/inspect"
	"recursiveai.org/go/onedocument/internal/leak"
	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/internal/zipio"
)

// Match is text to remove wherever it is: a literal, or a regular expression
// in the syntax of the regexp package. Text is matched as a reader sees it,
// across the runs, fields and revisions of one paragraph or string, never
// across paragraphs.
type Match struct {
	Literal    string
	Pattern    string
	IgnoreCase bool
}

// Plan says what to remove and how to mark it.
type Plan struct {
	Matches []Match
	Regions []Region

	// Mark replaces what is removed. A single character, by default U+2588,
	// is repeated once for each removed character; a longer string is written
	// once. Names that formulas and links use get an identifier of the form
	// REDACTEDA instead, the same for the same removed text.
	Mark string
	// HideLength writes HiddenLength mark characters, by default 8, however
	// long the removed text was.
	HideLength   bool
	HiddenLength int

	KeepThumbnails   bool // keep the preview picture, which is otherwise dropped
	SkipVerification bool // do not search the written file

	Limits diag.Limits
	// Converter reads inputs that are not Office Open XML packages. Without
	// it they are refused.
	Converter inspect.Converter
}

// Kind says why a redaction is not complete, or what else it changed.
type Kind string

// The kinds of gap.
const (
	RegionCopy          Kind = "region-copy"           // text a region removed is also somewhere else
	RegionFailed        Kind = "region-failed"         // the region found nothing
	RegionNotApplicable Kind = "region-not-applicable" // the region does not fit the kind of file
	PartName            Kind = "part-name"             // a part name holds a match and was not renamed
	PartNotXML          Kind = "part-not-xml"          // a part is not well-formed and was not read as XML
	EmbeddedPackage     Kind = "embedded-package"      // an embedded package could not be read
	OpaquePart          Kind = "opaque-part"           // content that is not text, such as a macro project
	SharedFormulaExtent Kind = "shared-formula-extent" // a formula reaches outside the removed cells
	PivotCacheSource    Kind = "pivot-cache-source"    // a PivotTable keeps a copy of removed cells
	AnimationsRemoved   Kind = "animations-removed"    // a slide lost its animations with a shape
)

// Gap is one thing the redaction could not do or check.
type Gap struct {
	Kind     Kind
	Location string
	// Unsearched reports that the search of the written file could not look
	// into this place.
	Unsearched bool
}

// open reports whether the gap may have left something in the file, so that
// it cannot be called verified. An opaque part that was searched does not, nor
// does a part that was not rewritten and in which the search found nothing.
func (g Gap) open() bool {
	if g.Unsearched {
		return true
	}
	switch g.Kind {
	case AnimationsRemoved, OpaquePart, PartName, PartNotXML, EmbeddedPackage:
		return false
	}
	return true
}

// Item counts the replacements in one part.
type Item struct {
	Category string // body, comments, headers-footers, shared-strings and so on
	Part     string
	Count    int
}

// Report says what a redaction did. It never holds removed text: a location
// that would is masked.
type Report struct {
	Items        []Item
	Replacements int
	Gaps         []Gap
	// Survivors are the places of the written file where a match was still
	// found.
	Survivors []string
	// Checked reports that the written file was searched, and Verified that
	// the search found nothing, that all of the file could be searched and
	// that every region was removed whole.
	Checked, Verified bool

	InputFormat  format.Format
	OutputFormat format.Format
	Converted    bool
}

func invalid(msg string) error {
	return diag.NewError(diag.ErrInvalid, "redact.plan", diag.Location{}, msg)
}

type job struct {
	plan    *Plan
	lim     diag.Limits
	res     []*regexp.Regexp
	needles []leak.Needle
	report  *Report
	copies  []string // text that regions removed
	ids     map[string]string
	depth   int
	items   map[[2]string]int
}

// Redact removes what the plan names from a file and returns the new package.
// The result is returned also when it could not be verified; the report says
// so, and it must be read before the file is passed on.
func Redact(data []byte, plan Plan) ([]byte, *Report, error) {
	j := &job{plan: &plan, lim: plan.Limits.WithDefaults(), report: &Report{}, ids: map[string]string{}, items: map[[2]string]int{}}
	if len(plan.Matches) == 0 && len(plan.Regions) == 0 {
		return nil, nil, invalid("the plan removes nothing")
	}
	if err := j.compile(); err != nil {
		return nil, nil, err
	}
	var convert func([]byte, format.Format, diag.Limits) ([]byte, error)
	if plan.Converter != nil {
		convert = plan.Converter.Convert
	}
	pkg, from, converted, err := scrub.Input(data, j.lim, convert)
	if err != nil {
		return nil, nil, err
	}
	j.report.InputFormat, j.report.Converted = from, converted
	if err := j.container(pkg); err != nil {
		return nil, nil, err
	}
	out, err := j.run(pkg, true)
	if err != nil {
		return nil, nil, err
	}
	info, err := format.DetectBytes(out)
	if err != nil {
		return nil, nil, err
	}
	j.report.OutputFormat = info.Format
	if !plan.SkipVerification {
		j.verify(out)
	}
	for k, n := range j.items {
		j.report.Items = append(j.report.Items, Item{k[0], j.mask(k[1]), n})
	}
	slices.SortFunc(j.report.Items, func(a, b Item) int {
		if c := strings.Compare(a.Part, b.Part); c != 0 {
			return c
		}
		return strings.Compare(a.Category, b.Category)
	})
	return out, j.report, nil
}

// ErrSamePath is returned by [File] when the output would replace the input.
var ErrSamePath = errors.New("onedocument: redaction does not write over its source")

// File is [Redact] from the file at src to the file at dst, which is replaced
// in one step. The source is never changed: dst must be another file.
func File(src, dst string, plan Plan) (*Report, error) {
	in, err := os.Stat(src)
	if err != nil {
		return nil, err
	}
	if out, err := os.Stat(dst); err == nil && os.SameFile(in, out) {
		return nil, ErrSamePath
	}
	if lim := plan.Limits.WithDefaults(); in.Size() > lim.MaxTotalSize {
		return nil, &diag.LimitError{Limit: "MaxTotalSize", Max: lim.MaxTotalSize}
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	out, report, err := Redact(data, plan)
	if err != nil {
		return report, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return report, err
	}
	_, err = tmp.Write(out)
	err = errors.Join(err, tmp.Chmod(0o644), tmp.Sync(), tmp.Close())
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return report, err
}

func (j *job) compile() error {
	for _, m := range j.plan.Matches {
		if (m.Literal == "") == (m.Pattern == "") {
			return invalid("a match is either a literal or a pattern")
		}
		expr := m.Pattern
		if m.Literal != "" {
			expr = regexp.QuoteMeta(m.Literal)
		}
		if len(expr) > 1<<16 {
			return invalid("the text to match is too long")
		}
		if m.IgnoreCase {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return invalid("the pattern is not a regular expression: " + err.Error())
		}
		j.res = append(j.res, re)
		n := leak.Needle{Literal: m.Literal, Fold: m.IgnoreCase}
		if m.Pattern != "" {
			n.Pattern = re
		}
		j.needles = append(j.needles, n)
	}
	return nil
}

// matches returns the non-empty matches of s, in order and merged where they
// overlap.
func (j *job) matches(s string) [][2]int {
	var out [][2]int
	for _, re := range j.res {
		for _, m := range re.FindAllStringIndex(s, -1) {
			if m[1] > m[0] {
				out = append(out, [2]int{m[0], m[1]})
			}
		}
	}
	slices.SortFunc(out, func(a, b [2]int) int { return a[0] - b[0] })
	n := 0
	for _, m := range out {
		if n > 0 && m[0] < out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], m[1])
			continue
		}
		out[n] = m
		n++
	}
	return out[:n]
}

// mark is what replaces n removed characters.
func (j *job) mark(n int) string {
	m := j.plan.Mark
	if m == "" {
		m = "\u2588"
	}
	if utf8.RuneCountInString(m) > 1 {
		return m
	}
	if j.plan.HideLength {
		if n = j.plan.HiddenLength; n <= 0 {
			n = 8
		}
	}
	return strings.Repeat(m, n)
}

// identifier is what replaces removed text in a name.
func (j *job) identifier(text string) string {
	if id, ok := j.ids[text]; ok {
		return id
	}
	code := ""
	for n := len(j.ids); ; n = n/26 - 1 {
		code = string(rune('A'+n%26)) + code
		if n < 26 {
			break
		}
	}
	j.ids[text] = "REDACTED" + code
	return j.ids[text]
}

// replace substitutes each match of s with what with returns for it.
func (j *job) replace(s string, with func(at [2]int) string) (string, int) {
	found := j.matches(s)
	if len(found) == 0 {
		return s, 0
	}
	var b strings.Builder
	last := 0
	for _, m := range found {
		b.WriteString(s[last:m[0]])
		b.WriteString(with(m))
		last = m[1]
	}
	b.WriteString(s[last:])
	return b.String(), len(found)
}

func (j *job) marked(s string) (string, int) {
	return j.replace(s, func(m [2]int) string { return j.mark(utf8.RuneCountInString(s[m[0]:m[1]])) })
}

func (j *job) mask(s string) string {
	out, _ := j.marked(s)
	for _, c := range j.copies {
		out = strings.ReplaceAll(out, c, j.mark(utf8.RuneCountInString(c)))
	}
	return out
}

func (j *job) count(category, part string, n int) {
	if n == 0 {
		return
	}
	j.items[[2]string{category, part}] += n
	j.report.Replacements += n
}

func (j *job) gap(kind Kind, location string) { j.add(Gap{Kind: kind, Location: location}) }

func (j *job) add(g Gap) {
	g.Location = j.mask(g.Location)
	if !slices.Contains(j.report.Gaps, g) && len(j.report.Gaps) < 1000 {
		j.report.Gaps = append(j.report.Gaps, g)
	}
}

// container counts matches in what the archive holds besides its parts, which
// the written file never carries over.
func (j *job) container(pkg []byte) error {
	if !bytes.HasPrefix(pkg, []byte("PK")) {
		return nil
	}
	r, err := zipio.NewReader(bytes.NewReader(pkg), int64(len(pkg)), j.lim)
	if err != nil {
		return err
	}
	texts := []string{r.Comment()}
	for _, e := range r.Entries() {
		texts = append(texts, e.Comment, string(e.Extra))
	}
	for i, t := range texts {
		j.count("zip-metadata", "entry "+strconv.Itoa(i), len(j.matches(t)))
	}
	return nil
}

// run redacts one package. Regions apply to the outer one only.
func (j *job) run(pkg []byte, outer bool) ([]byte, error) {
	d, err := scrub.Open(pkg, j.lim)
	if err != nil {
		return nil, err
	}
	if !j.plan.KeepThumbnails {
		for _, rel := range slices.Collect(d.Pkg.Relationships().All()) {
			if scrub.RelType(rel.Type) == "thumbnail" {
				d.DropRel(nil, rel.ID)
				if outer {
					j.count("thumbnail", "package", 1)
				}
			}
		}
	}
	if outer {
		j.regions(d)
	}
	if len(j.res) > 0 {
		// What nothing refers to is left out of the written file, so it need
		// not be edited, only counted as gone.
		for _, q := range d.Parts() {
			j.part(d, q)
		}
		j.relationships(d)
	}
	return d.Save()
}

func (j *job) verify(out []byte) {
	needles := slices.Clone(j.needles)
	for _, c := range j.copies {
		needles = append(needles, leak.Needle{Literal: c})
	}
	found := leak.Search(out, needles, j.lim)
	where := func(w string) string {
		if w == "" {
			return "the file"
		}
		return j.mask("/" + w)
	}
	for _, h := range found.Hits {
		if h.Needle >= len(j.needles) {
			if h.Where != "" {
				j.gap(RegionCopy, where(h.Where))
			}
		} else if s := where(h.Where); !slices.Contains(j.report.Survivors, s) {
			j.report.Survivors = append(j.report.Survivors, s)
		}
	}
	for _, g := range found.Gaps {
		kind := OpaquePart
		switch {
		case strings.Contains(g.Reason, "well-formed"):
			kind = PartNotXML
		case strings.Contains(g.Reason, "package"):
			kind = EmbeddedPackage
		}
		j.add(Gap{Kind: kind, Location: where(g.Where), Unsearched: true})
	}
	j.report.Checked = true
	j.report.Verified = len(j.report.Survivors) == 0 &&
		!slices.ContainsFunc(j.report.Gaps, Gap.open)
}
