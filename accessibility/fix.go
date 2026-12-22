package accessibility

import (
	"slices"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/markup"
)

// FixKind names a way of mending a finding.
type FixKind uint8

// The kinds of fix.
const (
	// FixDecorative marks an object decorative and clears its alternative text.
	FixDecorative FixKind = iota + 1
	// FixHeaderRow makes the first row of a table its header row.
	FixHeaderRow
	// FixAltText writes alternative text.
	FixAltText
	// FixTitle sets the title property.
	FixTitle
	// FixLanguage sets the default language of a document.
	FixLanguage
	// FixName renames a content control, table, sheet or section.
	FixName
)

var fixNames = [...]string{"none", "decorative", "header-row", "alt-text", "title", "language", "name"}

// String returns a short name, such as "header-row".
func (k FixKind) String() string {
	if int(k) < len(fixNames) {
		return fixNames[k]
	}
	return "none"
}

// Fix is a change to make for a finding. The zero Fix changes nothing and is
// never offered.
type Fix struct {
	kind FixKind
	text string
}

// Kind returns the kind of the fix.
func (f Fix) Kind() FixKind { return f.kind }

// MarkDecorative says that an object carries no information.
func MarkDecorative() Fix { return Fix{kind: FixDecorative} }

// SetHeaderRow makes the first row of the table its header row.
func SetHeaderRow() Fix { return Fix{kind: FixHeaderRow} }

// SetAltText describes an object in the words of text.
func SetAltText(text string) Fix { return Fix{FixAltText, text} }

// SetTitle sets the title of the file.
func SetTitle(title string) Fix { return Fix{FixTitle, title} }

// SetLanguage sets the default language of a document to a BCP 47 tag such as
// "en-GB".
func SetLanguage(tag string) Fix { return Fix{FixLanguage, tag} }

// SetName gives a content control, table, sheet or section a name.
func SetName(name string) Fix { return Fix{FixName, name} }

type fixer struct {
	kind  FixKind
	apply func(text string) error
}

// Fixes returns the kinds of fix [Finding.Apply] accepts for this finding,
// none where mending it takes a person working on the content.
func (f Finding) Fixes() []FixKind {
	out := make([]FixKind, len(f.fixes))
	for i, x := range f.fixes {
		out[i] = x.kind
	}
	return slices.Clip(out)
}

// Apply makes the fix on the document, workbook or presentation that was
// checked, which must not have had the object removed since. Saving it writes
// the change; nothing else is altered. It fails with [diag.ErrUnsupported] if
// the finding does not offer the kind of fix, and with [diag.ErrInvalid] if the
// fix lacks the words it needs.
func (f Finding) Apply(fix Fix) error {
	for _, x := range f.fixes {
		if x.kind != fix.kind {
			continue
		}
		switch fix.kind {
		case FixDecorative, FixHeaderRow:
		default:
			if strings.TrimSpace(fix.text) == "" {
				return diag.NewError(diag.ErrInvalid, "accessibility.empty-text", diag.Location{}, "the fix needs text")
			}
		}
		return x.apply(fix.text)
	}
	return diag.NewError(diag.ErrUnsupported, "accessibility.no-such-fix", diag.Location{},
		"the finding has no "+fix.kind.String()+" fix")
}

const (
	nsA     = "http://schemas.openxmlformats.org/drawingml/2006/main"
	strictA = "http://purl.oclc.org/ooxml/drawingml/main"
	nsAdec  = "http://schemas.microsoft.com/office/drawing/2017/decorative"
	// The extension that holds the decorative marker ([MS-ODRAWXML]).
	decorativeURI = "{C183D7F6-B498-43B3-948B-1728B52AA6E4}"
)

// nodeEdit applies a change to the node a finding is about.
type nodeEdit func(change func(markup.Node) error) error

// onNode edits a node of a tree that stays in memory until it is saved.
func onNode(n markup.Node) nodeEdit {
	return func(change func(markup.Node) error) error { return change(n) }
}

// altFixes are the fixes of a finding about the alternative text of non-visual
// properties (docPr or cNvPr), which edit reaches.
func altFixes(edit nodeEdit, strict bool) []fixer {
	return []fixer{
		{FixDecorative, func(string) error {
			return edit(func(n markup.Node) error { return markDecorative(n, strict) })
		}},
		{FixAltText, func(text string) error {
			return edit(func(n markup.Node) error { return n.SetAttr("", "descr", text) })
		}},
	}
}

func markDecorative(n markup.Node, strict bool) error {
	n.RemoveAttr("", "descr")
	n.RemoveAttr("", "title")
	space := nsA
	if strict {
		space = strictA
	}
	marker := `<adec:decorative xmlns:adec="` + nsAdec + `" val="1"/>`
	ext := `<a:ext xmlns:a="` + space + `" uri="` + decorativeURI + `">` + marker + `</a:ext>`
	list := n.Child(nsA, "extLst")
	if list.IsZero() {
		_, err := n.AppendXML(`<a:extLst xmlns:a="` + space + `">` + ext + `</a:extLst>`)
		return err
	}
	for e := range list.Elements() {
		if d := e.Child(nsAdec, "decorative"); !d.IsZero() {
			return d.SetAttr("", "val", "1")
		}
	}
	_, err := list.AppendXML(ext)
	return err
}

// isDecorative reports the marker on non-visual properties.
func isDecorative(n markup.Node) bool {
	for e := range n.Child(nsA, "extLst").Elements() {
		if d := e.Child(nsAdec, "decorative"); !d.IsZero() {
			v, _ := d.Attr("", "val")
			return v == "1" || v == "true"
		}
	}
	return false
}

// titleCheck adds the finding for an empty title property.
func (c *checker) titleCheck(props func() (*docprops.Properties, error)) error {
	if !c.wants(DocumentTitle) {
		return nil
	}
	p, err := props()
	if err != nil {
		return err
	}
	if title, _ := p.Get(docprops.Title); strings.TrimSpace(title) == "" {
		c.addAbout(DocumentTitle, "the file has no title", fixer{FixTitle, func(t string) error {
			return p.Set(docprops.Title, t)
		}})
	}
	return nil
}
