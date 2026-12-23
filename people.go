package onedocument

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/docprops"
)

// Person is a name that a file records: of somebody who wrote, changed or
// commented on it, or of an organisation.
type Person struct {
	// Role is "author", "last-modified-by", "manager", "company",
	// "comment-author" or "revision-author".
	Role string
	Name string
}

// People returns the names the file records: those of its document properties,
// then those of its comments and, in a word-processing document, of its
// tracked changes. Each is listed once for each role. Properties that cannot be
// read are left out. For a file read from another format it lists what the
// model kept; see [File.Losses].
func (f *File) People() []Person {
	var out []Person
	add := func(role, name string) {
		p := Person{role, strings.TrimSpace(name)}
		if p.Name != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	var props *docprops.Properties
	var err error
	switch {
	case f.Document() != nil:
		props, err = f.Document().Properties()
	case f.Workbook() != nil:
		props, err = f.Workbook().Properties()
	case f.Presentation() != nil:
		props, err = f.Presentation().Properties()
	}
	if err == nil && props != nil {
		for _, field := range []struct {
			role  string
			field docprops.Field
		}{
			{"author", docprops.Creator},
			{"last-modified-by", docprops.LastModifiedBy},
			{"manager", docprops.Manager},
			{"company", docprops.Company},
		} {
			v, _ := props.Get(field.field)
			add(field.role, v)
		}
	}
	if d := f.Document(); d != nil {
		for _, c := range d.Comments() {
			add("comment-author", c.Info().Author)
		}
		if revisions, err := d.Revisions(); err == nil {
			for _, r := range revisions {
				add("revision-author", r.Author)
			}
		}
	}
	if w := f.Workbook(); w != nil {
		for s := range w.Sheets() {
			for _, c := range s.Comments() {
				add("comment-author", c.Author)
			}
		}
	}
	if p := f.Presentation(); p != nil {
		for s := range p.Slides() {
			for _, c := range s.Comments() {
				add("comment-author", c.Author)
			}
		}
	}
	return out
}
