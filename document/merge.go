package document

import (
	"bytes"
	"context"
	"crypto/sha256"
	"recursiveai.org/go/onedocument/internal/stop"
	"recursiveai.org/go/onedocument/officecrypt"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// StyleConflict settles a style that both documents define differently. Styles
// are matched by name, whatever their ids.
type StyleConflict uint8

// The choices.
const (
	// KeepDestinationStyles gives the copied text the destination's style.
	KeepDestinationStyles StyleConflict = iota
	// UseSourceStyles replaces the destination's definition, which restyles
	// its own text too.
	UseSourceStyles
	// KeepBothStyles adds the source's style under a numbered name.
	KeepBothStyles
)

// MergeOptions chooses how [Document.Insert] combines two documents. The zero
// value copies the whole source, keeps the destination's styles and page setup,
// and continues lists that are defined alike.
type MergeOptions struct {
	Styles StyleConflict
	// RestartNumbering makes copied lists start again instead of continuing
	// a list with the same definition.
	RestartNumbering bool
	// KeepSourceSections gives the copied content the page setup, headers and
	// footers of the source's last section, in sections of its own. The
	// default continues the section it is put into; sections that end within
	// the copied content keep their own setup either way.
	KeepSourceSections bool
	// SourceStart and SourceCount choose body blocks of the source; a zero
	// count means all from SourceStart.
	SourceStart, SourceCount int
}

// MergeResolution is one thing the two documents both had, or one the
// destination did not have yet, and what was done about it.
type MergeResolution struct {
	// Code is "merge.style-conflict", "merge.list-continued",
	// "merge.list-restarted", "merge.bookmark-renamed" or
	// "merge.revision-author".
	Code string
	// Item is the style's name, the source's list id, the bookmark's name in
	// the source or the author.
	Item string
	// Resolution is "kept destination", "used source" or "kept both" for a
	// style, the destination's list id for a list, the new name of a bookmark
	// and "added" for an author.
	Resolution string
}

// MergeCounts says how much [Document.Insert] copied.
type MergeCounts struct {
	// Styles counts the styles added or replaced, Lists the list definitions
	// added.
	Styles, Lists int
	// Sections counts the section breaks and section setups copied, Headers and
	// Footers the header and footer parts.
	Sections, Headers, Footers    int
	Footnotes, Endnotes, Comments int
	// Revisions counts the tracked changes and ranges copied.
	Revisions int
	// Images counts the pictures and media copied, Parts the other parts, and
	// SharedImages those the destination already had, which are stored once.
	Images, Parts, SharedImages int
	// ExternalLinks counts the links to things outside the package.
	ExternalLinks int
}

// MergeReport says what [Document.Insert] did and could not carry over.
type MergeReport struct {
	// Resolutions lists what collided and how it was settled, styles first,
	// then lists, bookmarks and authors, and Copied what was copied.
	Resolutions []MergeResolution
	Copied      MergeCounts
	// Problems lists what was missing or broken in the source and was left
	// out. Codes start with "merge.".
	Problems []diag.Defect
	// Losses lists, by code and place, what the result holds differently from
	// the source or not at all: the destination's defaults, theme and
	// settings, comment replies, placeholder texts, macros, embedded fonts and
	// data bindings. Codes start with "merge.".
	Losses []diag.Loss
}

type merger struct {
	stop     *stop.Check
	dst, src *Document
	opts     MergeOptions
	report   *MergeReport
	seen     map[string]bool
	losses   diag.LossReport

	styles map[string]string // source style id to destination id
	nums   map[string]string // source numId to destination numId, "" to drop
	parts  map[*opc.Part]*opc.Part
	media  map[[32]byte]*opc.Part
	nextID map[string]int
	ids    map[[2]string]string
	names  map[string]bool // bookmark names in use
	// pendingStyles writes the copied styles once lists have their ids.
	pendingStyles func() error
	rename        map[string]string // source bookmark name to its new one
	authors       map[string]bool   // of the destination's tracked changes
}

func (m *merger) resolve(code, item, resolution string) {
	m.report.Resolutions = append(m.report.Resolutions, MergeResolution{"merge." + code, item, resolution})
}

func (m *merger) problem(code, part, msg string) {
	if !m.seen[code+part] {
		m.seen[code+part] = true
		m.report.Problems = append(m.report.Problems, diag.Defect{Code: "merge." + code, Severity: diag.Dropped, Message: msg, Location: diag.Location{Part: part}})
	}
}

// clone returns an independent copy of the document as it stands.
func (d *Document) clone() (*Document, error) {
	var b bytes.Buffer
	if _, err := d.WriteToContext(context.Background(), &b, officecrypt.WithoutEncryption()); err != nil {
		return nil, err
	}
	return OpenBytes(b.Bytes(), WithLimits(d.lim))
}

func blocksOf(body markup.Node) []markup.Node {
	var out []markup.Node
	for n := range body.Elements() {
		if !isW(n, "sectPr") {
			out = append(out, n)
		}
	}
	return out
}

// Append adds the content of src after that of d; see [Document.Insert].
func (d *Document) Append(src *Document, opts MergeOptions) (MergeReport, error) {
	return d.AppendContext(context.Background(), src, opts)
}

// AppendContext is [Document.Append], abandoned with the error of ctx when
// ctx is done. Cancelled before anything is copied, d is unchanged; cancelled
// later, it may hold parts of src whose references do not all resolve, and
// should be discarded.
func (d *Document) AppendContext(ctx context.Context, src *Document, opts MergeOptions) (MergeReport, error) {
	return d.InsertContext(ctx, src, -1, opts)
}

// Insert copies the body of src before the body block at (a negative at
// appends), with the styles, lists, notes, comments, bookmarks, pictures,
// headers and other parts it uses, renumbering whatever would collide. The
// destination's theme, fonts, settings and document defaults stay. src is not
// changed.
func (d *Document) Insert(src *Document, at int, opts MergeOptions) (MergeReport, error) {
	return d.InsertContext(context.Background(), src, at, opts)
}

// InsertContext is [Document.Insert], abandoned with the error of ctx when
// ctx is done. Cancelled before anything is copied, d is unchanged; cancelled
// later, it may hold parts of src whose references do not all resolve, and
// should be discarded.
func (d *Document) InsertContext(ctx context.Context, src *Document, at int, opts MergeOptions) (MergeReport, error) {
	var report MergeReport
	if d.pkg.Strict() != src.pkg.Strict() {
		return report, diag.NewError(diag.ErrUnsupported, "merge.conformance-mismatch", diag.Location{},
			"Strict and Transitional documents cannot be merged")
	}
	check := stop.New(ctx)
	if err := check.Err(); err != nil {
		return report, err
	}
	source, err := src.clone()
	if err != nil {
		return report, err
	}
	m := &merger{stop: check, dst: d, src: source, opts: opts, report: &report, seen: map[string]bool{},
		styles: map[string]string{}, nums: map[string]string{}, parts: map[*opc.Part]*opc.Part{},
		nextID: map[string]int{}, ids: map[[2]string]string{}, names: map[string]bool{}, rename: map[string]string{},
		authors: map[string]bool{}}
	err = m.run(at)
	if err == nil {
		err = check.Err()
	}
	report.Losses = m.losses.Losses()
	return report, err
}

// root is a piece of copied content: a node of the source and where it goes.
type mergeRoot struct {
	node     markup.Node
	from, to *opc.Part
}

func (m *merger) run(at int) error {
	dstRoot, err := m.dst.mainRoot()
	if err != nil {
		return err
	}
	dstBody, err := m.dst.emptyBody(dstRoot)
	if err != nil {
		return err
	}
	srcRoot, err := m.src.mainRoot()
	if err != nil {
		return err
	}
	srcBody := srcRoot.Child(nsW, "body")
	all := blocksOf(srcBody)
	if m.opts.SourceStart < 0 || m.opts.SourceStart > len(all) || m.opts.SourceCount < 0 {
		return invalid("merge.range", "the source has no such blocks")
	}
	blocks := all[m.opts.SourceStart:]
	if n := m.opts.SourceCount; n > 0 && n < len(blocks) {
		blocks = blocks[:n]
	}
	target := blocksOf(dstBody)
	if at > len(target) {
		return invalid("merge.position", "the destination has no such block")
	}
	if err := m.scanDestination(); err != nil {
		return err
	}

	if err := m.stop.Err(); err != nil {
		return err
	}

	// Gather everything that is copied: the blocks and what they refer to.
	var roots []mergeRoot
	for _, b := range blocks {
		roots = append(roots, mergeRoot{b, m.src.main, m.dst.main})
	}
	var lastSect markup.Node
	keep := m.opts.KeepSourceSections && m.opts.SourceStart+len(blocks) == len(all)
	if keep {
		if lastSect = srcBody.Child(nsW, "sectPr"); !lastSect.IsZero() {
			roots = append(roots, mergeRoot{lastSect, m.src.main, m.dst.main})
		}
	}
	bodyRoots := len(roots)
	// Headers and footers of the copied sections.
	rels, err := m.src.main.Relationships()
	if err != nil {
		return err
	}
	for i := range bodyRoots {
		for n := range roots[i].node.Descendants() {
			if isW(n, "headerReference") || isW(n, "footerReference") {
				id, _ := n.Attr(nsR, "id")
				for rel := range rels.All() {
					if p := rels.Part(rel); rel.ID == id && p != nil {
						if r := m.src.root(p, ""); !r.IsZero() {
							roots = append(roots, mergeRoot{r, p, nil})
						}
					}
				}
			}
		}
	}
	notes, err := m.notes(&roots)
	if err != nil {
		return err
	}
	if err := m.stop.Err(); err != nil {
		return err
	}
	if err := m.measureLosses(roots); err != nil {
		return err
	}
	if err := m.mapStyles(roots); err != nil {
		return err
	}
	if err := m.mapNumbering(roots); err != nil {
		return err
	}
	m.renameBookmarks(roots)
	for _, r := range roots {
		if err := m.stop.Step(); err != nil {
			return err
		}
		if err := m.rewrite(r.node); err != nil {
			return err
		}
	}
	// Relationships of what goes into existing parts.
	for i, r := range roots {
		if r.to == nil {
			continue // a header, copied whole with its relationships
		}
		if err := m.relate(roots[i]); err != nil {
			return err
		}
	}

	// Put the blocks in place.
	if at < 0 {
		at = len(target)
	}
	var before markup.Node
	if at < len(target) {
		before = target[at]
	}
	insert := func(fragment string) error {
		var err error
		switch {
		case !before.IsZero():
			_, err = before.InsertXMLBefore(fragment)
		case !dstBody.Child(nsW, "sectPr").IsZero():
			_, err = dstBody.Child(nsW, "sectPr").InsertXMLBefore(fragment)
		default:
			_, err = dstBody.AppendXML(fragment)
		}
		return err
	}
	w := writer(dstRoot)
	governing := dstBody.Child(nsW, "sectPr")
	for _, b := range target[min(at, len(target)):] {
		if s := b.Child(nsW, "pPr").Child(nsW, "sectPr"); !s.IsZero() {
			governing = s
			break
		}
	}
	if keep && !lastSect.IsZero() && at > 0 && !governing.IsZero() {
		if err := insert(w.el("p", w.el("pPr", string(governing.XML())))); err != nil {
			return err
		}
	}
	for _, r := range roots[:len(blocks)] {
		if r.node.Document() == nil || r.node.IsZero() {
			continue
		}
		if err := m.stop.Step(); err != nil {
			return err
		}
		if err := insert(m.fragment(r.node, dstRoot)); err != nil {
			return err
		}
	}
	if keep && !lastSect.IsZero() {
		sect := m.fragment(lastSect, dstRoot)
		switch body := dstBody.Child(nsW, "sectPr"); {
		case !before.IsZero():
			if err := insert(w.el("p", w.el("pPr", sect))); err != nil {
				return err
			}
		case body.IsZero():
			if _, err := dstBody.AppendXML(sect); err != nil {
				return err
			}
		default:
			if _, err := body.ReplaceXML(sect); err != nil {
				return err
			}
		}
	}
	for _, r := range roots[:len(blocks)] {
		if r.node.IsZero() {
			continue
		}
		for n := range r.node.Descendants() {
			if isW(n, "sectPr") && isW(n.Parent(), "pPr") {
				m.report.Copied.Sections++
			}
		}
	}
	if keep && !lastSect.IsZero() {
		m.report.Copied.Sections++
	}
	m.report.Copied.Footnotes, m.report.Copied.Endnotes = len(notes["footnotes"]), len(notes["endnotes"])
	m.report.Copied.Comments = len(notes["comments"])
	return m.putNotes(notes, dstRoot)
}

// scanDestination finds the ids and bookmark names the destination uses.
func (m *merger) scanDestination() error {
	stories, err := m.dst.Stories()
	if err != nil {
		return err
	}
	done := map[*opc.Part]bool{}
	for _, s := range stories {
		if done[s.part] {
			continue
		}
		done[s.part] = true
		for n := range m.dst.root(s.part, "").Descendants() {
			if family, attr := idOf(n); family != "" {
				if family == "revision" {
					m.authors[attrS(n, "author")] = true
				}
				v, _ := n.Attr(attr, idName(family))
				if i, err := strconv.Atoi(v); err == nil && i >= m.nextID[family] {
					m.nextID[family] = i + 1
				}
			}
			if isW(n, "bookmarkStart") {
				m.names[attrS(n, "name")] = true
			}
		}
	}
	return nil
}

// idOf says which space of ids an element's id belongs to, and the namespace
// of the attribute.
func idOf(n markup.Node) (family, space string) {
	if n.Is(nsWP, "docPr") {
		return "drawing", ""
	}
	switch wName(n) {
	case "bookmarkStart", "bookmarkEnd":
		return "bookmark", nsW
	case "permStart", "permEnd":
		return "permission", nsW
	case "ins", "del", "moveFrom", "moveTo", "rPrChange", "pPrChange", "sectPrChange", "tblPrChange", "tblPrExChange", "trPrChange",
		"tcPrChange", "tblGridChange", "numberingChange", "cellIns", "cellDel", "cellMerge",
		"moveFromRangeStart", "moveFromRangeEnd", "moveToRangeStart", "moveToRangeEnd",
		"customXmlInsRangeStart", "customXmlInsRangeEnd", "customXmlDelRangeStart", "customXmlDelRangeEnd":
		return "revision", nsW
	case "id":
		if isW(n.Parent(), "sdtPr") {
			return "control", nsW
		}
	}
	return "", ""
}

func idName(family string) string {
	if family == "control" {
		return "val"
	}
	return "id"
}

// rewrite gives copied content the ids, styles, lists and names it has in the
// destination.
func (m *merger) rewrite(root markup.Node) error {
	nodes := []markup.Node{root}
	for n := range root.Descendants() {
		nodes = append(nodes, n)
	}
	var drop []markup.Node
	for _, n := range nodes {
		if n.Kind() != markup.ElementNode {
			continue
		}
		n.RemoveAttr(nsW14, "paraId")
		n.RemoveAttr(nsW14, "textId")
		var err error
		if family, space := idOf(n); family != "" {
			old, _ := n.Attr(space, idName(family))
			k := [2]string{family, old}
			id, ok := m.ids[k]
			// Every drawing and control needs an id of its own.
			if !ok || family == "drawing" || family == "control" {
				if family == "revision" {
					m.report.Copied.Revisions++
				}
				id = strconv.Itoa(max(m.nextID[family], 1))
				m.nextID[family] = max(m.nextID[family], 1) + 1
				m.ids[k] = id
			}
			err = n.SetAttr(space, idName(family), id)
		}
		if family, _ := idOf(n); family == "revision" {
			if a := attrS(n, "author"); a != "" && !m.authors[a] {
				m.authors[a] = true
				m.resolve("revision-author", a, "added")
			}
		}
		switch wName(n) {
		case "pStyle", "rStyle", "tblStyle", "basedOn", "next", "link", "numStyleLink", "styleLink":
			if id, ok := m.styles[val(n)]; ok {
				err = setW(n, "val", id)
			}
		case "numId":
			if isW(n.Parent(), "numPr") {
				if id, ok := m.nums[val(n)]; ok {
					if id == "" {
						drop = append(drop, n.Parent())
					} else {
						err = setW(n, "val", id)
					}
				}
			}
		case "bookmarkStart":
			if to, ok := m.rename[attrS(n, "name")]; ok {
				err = setW(n, "name", to)
			}
		case "hyperlink":
			if to, ok := m.rename[attrS(n, "anchor")]; ok {
				err = setW(n, "anchor", to)
			}
		case "instrText":
			if s := n.Text(); m.renamed(s) != s {
				err = n.SetText(m.renamed(s))
			}
		case "fldSimple":
			if s := attrS(n, "instr"); m.renamed(s) != s {
				err = setW(n, "instr", m.renamed(s))
			}
		case "dataBinding":
			// The source's custom XML is not carried along.
			m.lose("data-binding", diag.Omitted, m.src.main.Name(), "a content control lost its binding to data of the source")
			drop = append(drop, n)
		}
		if err != nil {
			return err
		}
	}
	for _, n := range drop {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	return nil
}

// renamed gives a field instruction the new names of the bookmarks it refers
// to.
func (m *merger) renamed(instr string) string {
	f := strings.Fields(instr)
	if len(f) < 2 {
		return instr
	}
	switch strings.ToUpper(f[0]) {
	case "REF", "PAGEREF", "NOTEREF", "HYPERLINK":
	default:
		return instr
	}
	for _, word := range f[1:] {
		name := strings.Trim(word, `"`)
		if to, ok := m.rename[name]; ok {
			return strings.Replace(instr, name, to, 1)
		}
	}
	return instr
}

func (m *merger) renameBookmarks(roots []mergeRoot) {
	for _, r := range roots {
		for n := range r.node.Descendants() {
			name := attrS(n, "name")
			if !isW(n, "bookmarkStart") || !m.names[name] || name == "_GoBack" {
				continue
			}
			for i := 2; ; i++ {
				to := name + "_" + strconv.Itoa(i)
				if !m.names[to] {
					m.names[to], m.rename[name] = true, to
					m.resolve("bookmark-renamed", name, to)
					break
				}
			}
		}
	}
}

// fragment serialises a copied node with the declarations it needs in the
// destination.
func (m *merger) fragment(n, dstRoot markup.Node) string {
	need := map[string]string{}
	note := func(prefix string, at markup.Node) {
		if prefix == "" || prefix == "xml" || prefix == "xmlns" {
			return
		}
		uri, ok := at.LookupNamespace(prefix)
		if have, found := dstRoot.LookupNamespace(prefix); ok && (!found || have != uri) {
			need[prefix] = uri
		}
	}
	visit := func(e markup.Node) {
		note(e.Prefix(), e)
		for a := range e.Attrs() {
			note(a.Prefix, e)
		}
	}
	visit(n)
	for e := range n.Descendants() {
		if e.Kind() == markup.ElementNode {
			visit(e)
		}
	}
	xml := string(n.XML())
	if len(need) == 0 {
		return xml
	}
	// The source may let a reader pass over some of these.
	srcRoot := n.Document().Root()
	ignorable, _ := srcRoot.Attr(nsMC, "Ignorable")
	var decl strings.Builder
	var pass []string
	prefixes := make([]string, 0, len(need))
	for p := range need {
		prefixes = append(prefixes, p)
	}
	slices.Sort(prefixes)
	name := n.QName()
	end := strings.IndexByte(xml, '>')
	start := xml[:end]
	for _, p := range prefixes {
		if !strings.Contains(start, " xmlns:"+p+"=") {
			decl.WriteString(" xmlns:" + p + `="` + markup.Escape(need[p]) + `"`)
		}
		if slices.Contains(strings.Fields(ignorable), p) {
			pass = append(pass, p)
		}
	}
	if len(pass) > 0 {
		if _, ok := dstRoot.LookupNamespace("mc"); !ok {
			decl.WriteString(` xmlns:mc="` + nsMC + `"`)
		}
		decl.WriteString(` mc:Ignorable="` + strings.Join(pass, " ") + `"`)
	}
	return xml[:len(name)+1] + decl.String() + xml[len(name)+1:]
}

// notes finds the footnotes, endnotes and comments the roots refer to, gives
// them new ids and adds them to the roots.
func (m *merger) notes(roots *[]mergeRoot) (map[string][]markup.Node, error) {
	kinds := []struct {
		part, local string
		refs        []string
	}{
		{"footnotes", "footnote", []string{"footnoteReference"}},
		{"endnotes", "endnote", []string{"endnoteReference"}},
		{"comments", "comment", []string{"commentReference", "commentRangeStart", "commentRangeEnd"}},
	}
	out := map[string][]markup.Node{}
	n := len(*roots)
	for _, k := range kinds {
		from := m.src.related(k.part)
		have := map[string]markup.Node{}
		for c := range kids(m.src.root(from, k.part)) {
			if t := attrS(c, "type"); isW(c, k.local) && (t == "" || t == "normal") {
				have[attrS(c, "id")] = c
			}
		}
		next := 1
		for c := range kids(m.dst.root(m.dst.related(k.part), k.part)) {
			if i, ok := intAttr(c, "id"); ok && i >= next {
				next = i + 1
			}
		}
		ids := map[string]string{}
		var refs []markup.Node
		for _, r := range (*roots)[:n] {
			for e := range r.node.Descendants() {
				if slices.Contains(k.refs, wName(e)) {
					refs = append(refs, e)
				}
			}
		}
		for _, ref := range refs {
			old := attrS(ref, "id")
			note, ok := have[old]
			if !ok {
				m.problem(map[bool]string{true: "comment-missing", false: "note-missing"}[k.local == "comment"], m.src.main.Name(), "a reference to a "+k.local+" that is not there was left out")
				if p := ref.Parent(); isW(p, "r") && isW(ref, k.local+"Reference") {
					ref = p
				}
				if err := ref.Remove(); err != nil {
					return nil, err
				}
				continue
			}
			id, done := ids[old]
			if !done {
				id = strconv.Itoa(next)
				next++
				ids[old] = id
				if err := setW(note, "id", id); err != nil {
					return nil, err
				}
				out[k.part] = append(out[k.part], note)
				*roots = append(*roots, mergeRoot{note, from, nil})
			}
			if err := setW(ref, "id", id); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// putNotes writes the copied notes into the destination's parts.
func (m *merger) putNotes(notes map[string][]markup.Node, dstRoot markup.Node) error {
	separators := func(local string) string {
		w := writer(dstRoot)
		return w.el(local, w.el("p", w.el("r", w.el("separator", ""))), "type", "separator", "id", "-1") +
			w.el(local, w.el("p", w.el("r", w.el("continuationSeparator", ""))), "type", "continuationSeparator", "id", "0")
	}
	for _, kind := range []string{"footnotes", "endnotes", "comments"} {
		list := notes[kind]
		if len(list) == 0 {
			continue
		}
		inner := ""
		if kind != "comments" {
			inner = separators(strings.TrimSuffix(kind, "s"))
		}
		root, err := m.dst.ensurePart(kind, inner)
		if err != nil {
			return err
		}
		from, to := m.src.related(kind), m.dst.related(kind)
		for _, n := range list {
			if err := m.relate(mergeRoot{n, from, to}); err != nil {
				return err
			}
			if _, err := root.AppendXML(m.fragment(n, root)); err != nil {
				return err
			}
		}
	}
	return nil
}

// relate carries the relationships that copied content uses over to the part
// it goes into.
func (m *merger) relate(r mergeRoot) error {
	from, err := r.from.Relationships()
	if err != nil {
		return err
	}
	to, err := r.to.Relationships()
	if err != nil {
		return err
	}
	type use struct {
		node markup.Node
		attr markup.Attribute
	}
	var uses []use
	collect := func(n markup.Node) {
		for a := range n.Attrs() {
			if a.Prefix != "xmlns" && markup.Canonical(a.Name.Space) == nsR {
				uses = append(uses, use{n, a})
			}
		}
	}
	collect(r.node)
	for n := range r.node.Descendants() {
		if n.Kind() == markup.ElementNode {
			collect(n)
		}
	}
	ids := map[string]string{}
	var broken []markup.Node
	for _, u := range uses {
		old := u.attr.Value
		id, ok := ids[old]
		if !ok {
			var rel opc.Relationship
			found := false
			for x := range from.All() {
				if x.ID == old {
					rel, found = x, true
				}
			}
			switch {
			case !found && old == "":
				continue
			case !found:
				m.problem("relationship-missing", r.from.Name(), "content that names a missing relationship was left out")
			case rel.External:
				rel.ID = ""
				id = to.Set(rel).ID
				m.report.Copied.ExternalLinks++
			case from.Part(rel) == nil:
				m.problem("part-missing", r.from.Name(), "content whose part is missing was left out")
			default:
				p, err := m.copyPart(from.Part(rel))
				if err != nil {
					return err
				}
				id = to.Add(rel.Type, p).ID
			}
			ids[old] = id
		}
		if id == "" {
			// The whole object goes, so that nothing dangles.
			node := u.node
			for a := node; !a.IsZero() && a != r.node; a = a.Parent() {
				if isW(a, "drawing") || isW(a, "pict") || isW(a, "object") || isW(a, "headerReference") || isW(a, "footerReference") {
					node = a
				}
			}
			broken = append(broken, node)
			continue
		}
		if err := u.node.SetAttr(u.attr.Name.Space, u.attr.Name.Local, id); err != nil {
			return err
		}
	}
	for _, n := range broken {
		if !n.IsZero() && n.Parent().Kind() == markup.ElementNode {
			if err := n.Remove(); err != nil {
				return err
			}
		}
	}
	return nil
}

func contentKey(contentType string, data []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(contentType + "\x00"))
	h.Write(data)
	return [32]byte(h.Sum(nil))
}

// partData is the content of a source part with the changes made to its tree.
func (m *merger) partData(p *opc.Part) ([]byte, error) {
	m.src.mu.Lock()
	t := m.src.trees[p]
	m.src.mu.Unlock()
	if t != nil && t.err == nil {
		return t.doc.Bytes(), nil
	}
	return p.Data()
}

// freeName finds a name for a copy of a part that nothing has.
func freeName(pkg *opc.Package, name string) string {
	if pkg.Part(name) == nil {
		return name
	}
	dot := strings.LastIndexByte(name, '.')
	if dot < strings.LastIndexByte(name, '/') {
		dot = len(name)
	}
	stem := strings.TrimRight(name[:dot], "0123456789")
	for i := 1; ; i++ {
		if n := stem + strconv.Itoa(i) + name[dot:]; pkg.Part(n) == nil {
			return n
		}
	}
}

// copyPart copies a part of the source with everything it points to. Pictures
// and media with equal content are stored once.
func (m *merger) copyPart(first *opc.Part) (*opc.Part, error) {
	if m.media == nil {
		m.media = map[[32]byte]*opc.Part{}
		for p := range m.dst.pkg.Parts() {
			if isMedia(p.ContentType()) {
				data, err := p.Data()
				if err != nil {
					return nil, err
				}
				m.media[contentKey(p.ContentType(), data)] = p
			}
		}
	}
	var queue []*opc.Part
	one := func(p *opc.Part) (*opc.Part, error) {
		if c := m.parts[p]; c != nil {
			return c, nil
		}
		data, err := m.partData(p)
		if err != nil {
			return nil, err
		}
		key := contentKey(p.ContentType(), data)
		if c := m.media[key]; c != nil && isMedia(p.ContentType()) {
			m.parts[p] = c
			m.report.Copied.SharedImages++
			return c, nil
		}
		c, err := m.dst.pkg.Add(freeName(m.dst.pkg, p.Name()), p.ContentType(), bytes.Clone(data))
		if err != nil {
			return nil, err
		}
		m.parts[p] = c
		switch t := p.ContentType(); {
		case isMedia(t):
			m.report.Copied.Images++
		case strings.HasSuffix(t, ".header+xml"):
			m.report.Copied.Headers++
		case strings.HasSuffix(t, ".footer+xml"):
			m.report.Copied.Footers++
		default:
			m.report.Copied.Parts++
		}
		if isMedia(p.ContentType()) {
			m.media[key] = c
		} else {
			queue = append(queue, p)
		}
		return c, nil
	}
	out, err := one(first)
	if err != nil {
		return nil, err
	}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		from, err := p.Relationships()
		if err != nil {
			return nil, err
		}
		to, err := m.parts[p].Relationships()
		if err != nil {
			return nil, err
		}
		for rel := range from.All() {
			if t := from.Part(rel); !rel.External && t != nil {
				c, err := one(t)
				if err != nil {
					return nil, err
				}
				id := rel.ID
				added := to.Add(rel.Type, c)
				to.Remove(added.ID)
				added.ID = id
				to.Set(added)
				continue
			}
			to.Set(rel)
		}
	}
	return out, nil
}

func isMedia(ct string) bool {
	return strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "video/")
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
