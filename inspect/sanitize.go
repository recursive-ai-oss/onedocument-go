package inspect

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/format"
	"recursiveai.org/go/onedocument/internal/leak"
	"recursiveai.org/go/onedocument/internal/scrub"
	"recursiveai.org/go/onedocument/internal/stop"
)

// Status is what became of a category.
type Status string

// The statuses.
const (
	Removed       Status = "removed"
	NothingFound  Status = "nothing-found"
	PartlyRemoved Status = "partly-removed"
	ReportOnly    Status = "report-only"
	NotSelected   Status = "not-selected"
)

// KeptKind says why something of a selected category was left in the file.
type KeptKind string

// The reasons.
const (
	Referenced  KeptKind = "referenced"            // something else in the document uses it
	Unsupported KeptKind = "unsupported-construct" // removing it would damage the file
	FoundOnly   KeptKind = "report-only"           // the category is never removed
)

// Kept is content that was found and left.
type Kept struct {
	Finding
	Kind KeptKind
}

// Report says what [Sanitize] found, removed and left.
type Report struct {
	Statuses map[Category]Status
	Removed  []Finding
	Kept     []Kept
	Before   []Finding // the inspection of the input
	After    []Finding // the inspection of the written file, all categories

	// Copies are places of the written file that still hold text that was
	// removed somewhere else, such as a chart's cached copy of a hidden cell.
	// They are not removed: redact the text to do that.
	Copies []Finding
	// Unsearched lists what could not be examined or searched for copies.
	Unsearched []string
	// Dropped are the parts left out because nothing referred to them.
	Dropped []string

	// Verified reports that nothing is left to look at: everything selected
	// is gone, nothing was kept or could only be reported, no copy of removed
	// content was found and all of the file could be examined. It says
	// nothing about categories that were not selected.
	Verified bool

	InputFormat  format.Format
	OutputFormat format.Format
	Converted    bool // the input was of another format than the output's family
	// Losses is what the conversion did not carry over, or nil. None of it is
	// in the written file.
	Losses *diag.LossReport
}

// Sanitize removes hidden and personal content from a file and returns the new
// package. Without options it removes the categories for which
// [Category.Default] holds; see [Only], [Except] and [All].
//
// The result is inspected again before it is returned. When a selected
// category is still found there and no [Kept] entry accounts for it, the
// error matches [ErrNotVerified] and no file is returned.
func Sanitize(data []byte, opts ...Option) ([]byte, *Report, error) {
	return SanitizeContext(context.Background(), data, opts...)
}

// SanitizeContext is [Sanitize] that ends with the error of ctx once ctx is
// done, with no file and no report.
func SanitizeContext(ctx context.Context, data []byte, opts ...Option) ([]byte, *Report, error) {
	c := newConfig(opts)
	c.stop = stop.New(ctx)
	if err := c.stop.Err(); err != nil {
		return nil, nil, err
	}
	out, r, err := c.sanitize(ctx, data)
	if e := c.stop.Err(); e != nil {
		return nil, nil, e
	}
	return out, r, err
}

func (c *config) sanitize(ctx context.Context, data []byte) ([]byte, *Report, error) {
	pkg, from, converted, losses, err := c.input(ctx, data)
	if err != nil {
		return nil, nil, err
	}
	d, err := c.open(pkg)
	if err != nil {
		return nil, nil, err
	}
	items, err := scan(d)
	if err != nil {
		return nil, nil, err
	}
	r := &Report{Statuses: map[Category]Status{}, Before: findings(items), InputFormat: from, Converted: converted, Losses: losses}
	before := map[string]bool{}
	for q := range d.Pkg.Parts() {
		before[q.Name()] = true
	}

	// Tracked changes are accepted through the document model, which knows how
	// paragraphs and table rows join; the rest then works on its result.
	if d.Kind == scrub.Word && c.selected(Revisions) && slices.ContainsFunc(items, func(it *item) bool { return it.Category == Revisions }) {
		if accepted, err := acceptAll(pkg, c.lim); err != nil {
			return nil, nil, err
		} else {
			if d, err = c.open(accepted); err != nil {
				return nil, nil, err
			}
			if items, err = scan(d); err != nil {
				return nil, nil, err
			}
			for _, f := range r.Before {
				if f.Category == Revisions {
					r.Removed = append(r.Removed, f)
				}
			}
		}
	}

	var texts []removedText
	for _, it := range items {
		if err := c.stop.Err(); err != nil {
			return nil, nil, err
		}
		if len(it.fns) == 0 || it.keep != "" || !c.selected(it.Category) || it.Category.ReportOnly() {
			continue
		}
		it.texts = append(it.texts, it.removeAll()...)
		for _, t := range it.texts {
			if copied(it.Category) || it.Category == Properties {
				texts = append(texts, removedText{it.Category, t})
			}
		}
	}
	for _, it := range items {
		if !c.selected(it.Category) && !it.Category.ReportOnly() || it.Count == 0 {
			continue
		}
		switch {
		case it.Category.ReportOnly():
			r.Kept = append(r.Kept, Kept{it.Finding, FoundOnly})
		case it.keep != "":
			r.Kept = append(r.Kept, Kept{it.Finding, it.keep})
		default:
			r.Removed = append(r.Removed, it.Finding)
		}
	}

	out, err := d.Save()
	if err != nil {
		return nil, nil, err
	}
	if err := r.verify(c, out, texts); err != nil {
		return nil, r, err
	}
	after, err := c.open(out)
	if err != nil {
		return nil, r, err
	}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		if after.Pkg.Part(name) == nil {
			r.Dropped = append(r.Dropped, name)
		}
	}
	return out, r, nil
}

// verify reads the written file again and fills in what it shows.
func (r *Report) verify(c *config, out []byte, texts []removedText) error {
	info, err := format.DetectBytes(out)
	if err != nil {
		return err
	}
	r.OutputFormat = info.Format
	d, err := c.open(out)
	if err != nil {
		return err
	}
	items, err := scan(d)
	if err != nil {
		return err
	}
	r.After = findings(items)
	for _, cat := range categories {
		found := func(list []Finding) bool {
			return slices.ContainsFunc(list, func(f Finding) bool { return f.Category == cat })
		}
		kept := slices.ContainsFunc(r.Kept, func(k Kept) bool { return k.Category == cat })
		switch {
		case cat.ReportOnly() && found(r.Before):
			r.Statuses[cat] = ReportOnly
		case cat.ReportOnly():
			r.Statuses[cat] = NothingFound
		case !c.selected(cat):
			r.Statuses[cat] = NotSelected
		case kept:
			r.Statuses[cat] = PartlyRemoved
		case found(r.Before):
			r.Statuses[cat] = Removed
		default:
			r.Statuses[cat] = NothingFound
		}
		if !c.selected(cat) || cat.ReportOnly() {
			continue
		}
		for _, f := range r.After {
			if f.Category == cat && !slices.ContainsFunc(r.Kept, func(k Kept) bool { return k.Category == cat && k.Part == f.Part }) {
				return fmt.Errorf("%w: %s is still found in %s", ErrNotVerified, cat, f.Part)
			}
		}
	}
	r.Unsearched = unexamined(d, items)
	r.copies(c, d, out, texts)
	r.Verified = len(r.Copies) == 0 && len(r.Unsearched) == 0 && len(r.Kept) == 0
	return nil
}

type removedText struct {
	cat  Category
	text string
}

// copied reports whether copies of what a category holds are looked for
// everywhere. Properties are looked for too, but not in what the document
// shows, see shown: a title is commonly also a heading.
func copied(c Category) bool {
	switch c {
	case Comments, HiddenText, InvisibleContent, OffSlideContent, HiddenRowsColumns, HiddenSheets, HiddenSlides, SpeakerNotes:
		return true
	}
	return false
}

const (
	minCopy   = 6    // shorter text turns up by chance
	maxCopies = 2000 // texts searched for
)

func (r *Report) copies(c *config, d *scrub.Doc, out []byte, texts []removedText) {
	var needles []leak.Needle
	var cats []Category
	seen := map[string]bool{}
	// Content first: it is looked for in more places than a property is.
	slices.SortStableFunc(texts, func(a, b removedText) int {
		rank := func(t removedText) int {
			if t.cat == Properties {
				return 1
			}
			return 0
		}
		return rank(a) - rank(b)
	})
	for _, t := range texts {
		s := strings.TrimSpace(t.text)
		if utf8.RuneCountInString(s) < minCopy || seen[s] {
			continue
		}
		if len(needles) == maxCopies {
			r.Unsearched = append(r.Unsearched, "more removed texts than are searched for")
			break
		}
		seen[s] = true
		needles = append(needles, leak.Needle{Literal: s})
		cats = append(cats, t.cat)
	}
	if len(needles) == 0 || !bytes.HasPrefix(out, []byte("PK")) {
		return
	}
	found := leak.Search(out, needles, c.lim)
	for _, h := range found.Hits {
		if cats[h.Needle] == Properties && shown(d, h.Where) {
			continue
		}
		part, _, _ := strings.Cut(h.Where, "!")
		if part != "" {
			part = "/" + part
		}
		f := Finding{Category: cats[h.Needle], Part: part, Detail: "a copy of removed text", Count: 1}
		if !slices.Contains(r.Copies, f) {
			r.Copies = append(r.Copies, f)
		}
	}
	for _, g := range found.Gaps {
		r.Unsearched = append(r.Unsearched, g.Where+": "+g.Reason)
	}
}

// The kinds of part, by content type, whose text a reader of the document
// sees, or that hold the words of its styles and themes.
var shownTypes = []string{".main+xml", "header+xml", "footer+xml", "footnotes+xml", "endnotes+xml", "comments+xml",
	"slide+xml", "slidelayout+xml", "slidemaster+xml", "notesslide+xml", "notesmaster+xml", "handoutmaster+xml",
	"worksheet+xml", "sharedstrings+xml", "table+xml", "chart+xml", "chartex+xml", "drawing+xml", "vmldrawing",
	"diagram", "styles", "numbering+xml", "theme+xml", "fonttable+xml", "websettings+xml", "glossary", "pivot"}

// shown reports whether a place the search names is one where a property's
// value is no leak: what the document displays, or the archive's own lists.
// Inside another package, its properties and custom data are not displayed.
func shown(d *scrub.Doc, where string) bool {
	steps := strings.Split(where, "!")
	q := d.Pkg.Part("/" + steps[0])
	if q == nil {
		return true
	}
	if len(steps) > 1 {
		last := strings.ToLower(steps[len(steps)-1])
		return !strings.HasPrefix(last, "docprops/") && !strings.HasPrefix(last, "customxml/") && !strings.Contains(last, "/media/")
	}
	ct := strings.ToLower(q.ContentType())
	return slices.ContainsFunc(shownTypes, func(t string) bool { return strings.Contains(ct, t) })
}

func acceptAll(pkg []byte, lim diag.Limits) ([]byte, error) {
	doc, err := document.OpenBytes(pkg, document.WithLimits(lim))
	if err != nil {
		return nil, err
	}
	defer doc.Close()
	if err := doc.AcceptAll(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if _, err := doc.WriteZipTo(&b); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
