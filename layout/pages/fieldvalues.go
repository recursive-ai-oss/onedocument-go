package pages

// What fields show in a layout: the values that depend on pages are worked out
// here, the others by the engine of package document.

import (
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/document"
	"recursiveai.org/go/onedocument/internal/fieldhook"
	"recursiveai.org/go/onedocument/markup"
)

// WithTime sets the current date and time that DATE and TIME fields show where
// fields are computed, see [WithUpdatedFields]; its time zone is also the one
// the dates of the document are shown in. Without it, and with a zero time,
// DATE and TIME show what the document stores: layout never reads the clock.
func WithTime(t time.Time) Option { return option(func(c *config) { c.env.Time = t }) }

// WithFileName sets the path of the file, which FILENAME fields show where
// fields are computed. Without it they show what the document stores.
func WithFileName(path string) Option { return option(func(c *config) { c.env.FileName = path }) }

// evaluate computes what a field shows in place of its stored result, at the
// paragraph where it starts. PAGE, NUMPAGES, SECTION, SECTIONPAGES, PAGEREF,
// NOTEREF, REF, STYLEREF and SEQ are always computed; others only where fields
// are updated, and SYMBOL also where it stores nothing.
func (b *builder) evaluate(f *openField, instr string, para document.Paragraph) {
	if len(instr) > maxInstruction {
		return
	}
	id, a := f.id, b.a
	code := document.ParseFieldCode(instr)
	set := func(v string) { f.value, f.has = v, true }
	// A value the field stores already is shown by its own runs.
	changed := func(v string) {
		if v != a.fields.Stored(id) {
			set(v)
		}
	}
	switch code.Type {
	case "PAGE":
		set(b.pageField(id, code))
		return
	case "NUMPAGES":
		v := b.fact(factKey{what: "numpages"}, "1", func(m *pageMap) string { return strconv.Itoa(len(m.res.Pages)) })
		b.dynamic = true
		set(formatField(number(v), code, "decimal"))
		return
	case "SECTION", "SECTIONPAGES":
		index := b.section
		if b.header != nil {
			index = b.header.section
			b.dynamic = true
		}
		if code.Type == "SECTION" {
			set(formatField(index+1, code, "decimal"))
			return
		}
		v := b.fact(factKey{what: "sectionpages", n: index}, "1", func(m *pageMap) string { return strconv.Itoa(m.res.SectionPages(index)) })
		set(formatField(number(v), code, "decimal"))
		return
	case "PAGEREF":
		if v, ok := b.pageRef(id, code, para); ok {
			changed(v)
		}
		return
	case "NOTEREF":
		if v, ok := b.noteRefValue(id, code); ok {
			changed(v)
		}
		return
	case "STYLEREF":
		if b.header != nil {
			if v, ok := b.headerStyleRef(id, instr, code); ok {
				changed(v)
			}
			return
		}
	case "REF", "SEQ":
	case "SYMBOL":
		if !a.update && a.fields.Stored(id) != "" {
			return
		}
	default:
		if !a.update {
			return
		}
	}
	switch v, status := a.fields.Value(id, instr); status {
	case fieldhook.Computed:
		f.font = v.Font
		set(v.Text)
	case fieldhook.Missing:
		b.note("layout.field-source-missing")
	}
}

// pageRef is the page of a bookmark as a PAGEREF field writes it (ECMA-376
// Part 1, 17.16.5).
func (b *builder) pageRef(id markup.Node, code document.FieldCode, para document.Paragraph) (string, bool) {
	if len(code.Arguments) == 0 {
		return "", false
	}
	a := b.a
	mark, ok := a.bookmarks[strings.ToLower(code.Arguments[0])]
	if !ok {
		b.note("layout.field-source-missing")
		return "", false
	}
	_, relative := code.Switch("p")
	position := "below"
	if a.order[mark] <= a.order[para.Node()] {
		position = "above"
	}
	shown := b.shownRuns
	return b.fact(factKey{what: "pageref", node: id}, "1", func(m *pageMap) string {
		i, found := m.paras[mark]
		page := m.page(i, found)
		if page == nil {
			return "1"
		}
		text := page.Printed
		if _, ok := code.Switch("*"); ok {
			text = formatField(page.printed, code, "decimal")
		}
		if !relative {
			return text
		}
		own, placed := m.runs[shown[id]]
		if !placed {
			own, placed = m.paras[para.Node()]
		}
		if placed && own == i {
			return position
		}
		return "on page " + text
	}), true
}

// noteRefValue is the mark of the note in a bookmark, as this layout numbers
// it.
func (b *builder) noteRefValue(id markup.Node, code document.FieldCode) (string, bool) {
	if len(code.Arguments) == 0 {
		return "", false
	}
	note, ok := b.a.fields.Note(id, code.Arguments[0])
	if !ok {
		b.note("layout.field-source-missing")
		return "", false
	}
	if _, relative := code.Switch("p"); relative {
		if note.Above {
			return "above", true
		}
		return "below", true
	}
	if note.Mark != "" {
		return note.Mark, true
	}
	info := b.a.byRef[note.Reference]
	if info == nil {
		return "", false
	}
	return b.noteMark(info), true
}

// headerStyleRef is what STYLEREF shows in a header or footer of the page
// being made: the first text of the style on the page, with \l the last, else
// the nearest before the page, else the first after it.
func (b *builder) headerStyleRef(id markup.Node, instr string, code document.FieldCode) (string, bool) {
	matches := b.a.fields.Styled(id, instr)
	if len(matches) == 0 {
		return "", false
	}
	_, last := code.Switch("l")
	page := b.header.page
	b.dynamic = true
	return b.fact(factKey{what: "styleref", node: id, n: page}, b.a.fields.Stored(id), func(m *pageMap) string {
		placed := m.placed(id, matches)
		// The first on the page or after it, and the first after it.
		from := sort.Search(len(placed), func(i int) bool { return placed[i].page >= page })
		to := sort.Search(len(placed), func(i int) bool { return placed[i].page > page })
		switch {
		case from < to && last:
			return placed[to-1].text
		case from < to:
			return placed[from].text
		case from > 0:
			return placed[from-1].text
		case len(placed) > 0:
			return placed[0].text
		}
		return b.a.fields.Stored(id)
	}), true
}

// placedText is a text of a style on the page it starts on.
type placedText struct {
	page int
	text string
}

// placed returns the matches of a STYLEREF field that are on a page, by page.
func (m *pageMap) placed(id markup.Node, matches []fieldhook.Match) []placedText {
	if out, ok := m.styled[id]; ok {
		return out
	}
	out := []placedText{}
	for _, match := range matches {
		at, found := m.runs[match.Run]
		if !found {
			at, found = m.paras[match.Paragraph]
		}
		if found {
			out = append(out, placedText{at, match.Text})
		}
	}
	slices.SortStableFunc(out, func(a, b placedText) int { return a.page - b.page })
	if m.styled == nil {
		m.styled = map[markup.Node][]placedText{}
	}
	m.styled[id] = out
	return out
}
