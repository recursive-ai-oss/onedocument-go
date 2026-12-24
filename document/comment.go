package document

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

const (
	nsW15    = "http://schemas.microsoft.com/office/word/2012/wordml"
	nsW16cid = "http://schemas.microsoft.com/office/word/2016/wordml/cid"
	nsW16cex = "http://schemas.microsoft.com/office/word/2018/wordml/cex"

	relCommentsExtended   = "http://schemas.microsoft.com/office/2011/relationships/commentsExtended"
	relCommentsIDs        = "http://schemas.microsoft.com/office/2016/09/relationships/commentsIds"
	relCommentsExtensible = "http://schemas.microsoft.com/office/2018/08/relationships/commentsExtensible"

	dateLayout = "2006-01-02T15:04:05Z"
)

// CommentInfo says who made a comment and when.
type CommentInfo struct {
	Author, Initials string
	// Date is written in UTC to the second; the zero time writes none. The
	// clock is never read.
	Date time.Time
}

// Comment is a comment (ECMA-376 Part 1, 17.13.4). Replies and the resolved
// state are those of Word's extension parts ([MS-DOCX]).
type Comment struct {
	d    *Document
	part *opc.Part
	node markup.Node
}

// Comments returns the comments of the document in the order they are stored,
// replies included.
func (d *Document) Comments() []*Comment {
	var out []*Comment
	stories := d.notes("comments", "comments", "comment", CommentStory)
	if len(stories) > 0 {
		// The index checks the markers of the comments as it is built. A main
		// part that cannot be read is reported where it is used.
		_, _ = d.index()
	}
	for _, s := range stories {
		out = append(out, &Comment{d, s.part, s.node})
	}
	return out
}

// ID returns the id the reference and range markers of the comment name.
func (c *Comment) ID() int {
	id, _ := intAttr(c.node, "id")
	return id
}

// Info returns the author, initials and date. A date without a zone is taken to
// be UTC.
func (c *Comment) Info() CommentInfo {
	info := CommentInfo{Author: attrS(c.node, "author"), Initials: attrS(c.node, "initials")}
	if s, ok := attr(c.node, "date"); ok {
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05"} {
			if t, err := time.Parse(layout, s); err == nil {
				info.Date = t
				break
			}
		}
	}
	return info
}

// SetInfo changes who made the comment and when. An empty author or initials
// are written as such; the zero time removes the date. Replies and the
// resolved state stay.
func (c *Comment) SetInfo(info CommentInfo) error {
	if err := setW(c.node, "author", info.Author); err != nil {
		return err
	}
	if info.Initials == "" {
		c.node.RemoveAttr(nsW, "initials")
	} else if err := setW(c.node, "initials", info.Initials); err != nil {
		return err
	}
	if info.Date.IsZero() {
		c.node.RemoveAttr(nsW, "date")
	} else if err := setW(c.node, "date", info.Date.UTC().Format(dateLayout)); err != nil {
		return err
	}
	return c.setDateUTC(info.Date)
}

// setDateUTC keeps the date that Word's extensible comment part repeats, which
// is found through the durable id ([MS-DOCX]).
func (c *Comment) setDateUTC(t time.Time) error {
	id, ok := c.d.entry(c.d.extension(relCommentsIDs), nsW16cid, "paraId", c.paraID()).Attr(nsW16cid, "durableId")
	if !ok {
		return nil
	}
	n := c.d.entry(c.d.extension(relCommentsExtensible), nsW16cex, "durableId", id)
	if n.IsZero() {
		return nil
	}
	if t.IsZero() {
		n.RemoveAttr(nsW16cex, "dateUtc")
		return nil
	}
	return n.SetAttr(nsW16cex, "dateUtc", t.UTC().Format(dateLayout))
}

// Story returns the content of the comment.
func (c *Comment) Story() *Story {
	return &Story{container{c.d, c.part, c.node}, CommentStory, c.ID()}
}

// Text returns the text of the comment, paragraphs separated by line feeds.
func (c *Comment) Text() string { return c.Story().Text() }

// SetText replaces the text of the comment; see [Story.SetText]. The identity
// that replies and the resolved state hang on stays.
func (c *Comment) SetText(text string) error {
	id := c.paraID()
	if err := c.Story().SetText(text); err != nil {
		return err
	}
	if id == "" {
		return nil
	}
	return c.setParaID(id)
}

func (c *Comment) lastParagraph() markup.Node {
	var last markup.Node
	for p := range c.Story().Paragraphs() {
		last = p.node
	}
	return last
}

// paraID returns the w14:paraId of the last paragraph, which names the comment
// in the extension parts.
func (c *Comment) paraID() string {
	v, _ := c.lastParagraph().Attr(nsW14, "paraId")
	return strings.ToUpper(v)
}

func (c *Comment) setParaID(id string) error {
	p := c.lastParagraph()
	if p.IsZero() {
		return nil
	}
	if err := declare(p.Document().Root(), "w14", nsW14); err != nil {
		return err
	}
	return p.SetAttr(nsW14, "paraId", id)
}

// declare makes a namespace usable on the root of a part, and lists it as one
// that may be ignored (ECMA-376 Part 3, 10.1.1).
func declare(root markup.Node, prefix, space string) error {
	p, ok := root.LookupPrefix(space)
	if !ok || p == "" {
		if _, taken := root.LookupNamespace(prefix); taken {
			return invalid("docx.prefix", "the prefix "+prefix+" is bound to another namespace")
		}
		if err := root.SetAttr(markup.XMLNSNamespace, prefix, space); err != nil {
			return err
		}
		p = prefix
	}
	if mc, ok := root.LookupPrefix(nsMC); !ok || mc == "" {
		if err := root.SetAttr(markup.XMLNSNamespace, "mc", nsMC); err != nil {
			return err
		}
	}
	ignorable, _ := root.Attr(nsMC, "Ignorable")
	if slices.Contains(strings.Fields(ignorable), p) {
		return nil
	}
	return root.SetAttr(nsMC, "Ignorable", strings.TrimSpace(ignorable+" "+p))
}

// extension returns the root of the comment extension part of the relationship
// type, or the zero Node.
func (d *Document) extension(rel string) markup.Node {
	rels, err := d.main.Relationships()
	if err != nil {
		return markup.Node{}
	}
	for r := range rels.ByType(rel) {
		if p := rels.Part(r); p != nil {
			return d.root(p, "")
		}
	}
	return markup.Node{}
}

func (c *Comment) extended() markup.Node {
	return c.d.entry(c.d.extension(relCommentsExtended), nsW15, "paraId", c.paraID())
}

// commentAround returns the comment that holds the paragraph, when it is one
// of those the document lists, or the zero Node.
func commentAround(n markup.Node) markup.Node {
	for ; !n.IsZero(); n = n.Parent() {
		if isW(n, "comment") {
			if t := attrS(n, "type"); (t == "" || t == "normal") && inStory(n) {
				return n
			}
			break
		}
	}
	return markup.Node{}
}

// entry returns the child of an extension part whose attribute has the value.
func (d *Document) entry(root markup.Node, space, attribute, value string) markup.Node {
	if value == "" || root.IsZero() {
		return markup.Node{}
	}
	x, err := d.index()
	if err != nil {
		return markup.Node{}
	}
	n, _ := x.find(itemKey{root.Document(), itemEntry, attribute + " " + strings.ToUpper(value)}, func(n markup.Node) bool {
		v, ok := n.Attr(space, attribute)
		return ok && strings.EqualFold(v, value) && n.Parent() == root
	})
	return n
}

// Done reports a comment marked as resolved.
func (c *Comment) Done() bool {
	v, ok := c.extended().Attr(nsW15, "done")
	return ok && onOff(v)
}

// Parent returns the comment this one replies to.
func (c *Comment) Parent() (*Comment, bool) {
	id, ok := c.extended().Attr(nsW15, "paraIdParent")
	if !ok {
		return nil, false
	}
	if x, err := c.d.index(); err == nil {
		p, ambiguous := x.find(itemKey{kind: itemParagraph, value: strings.ToUpper(id)}, func(p markup.Node) bool {
			v, _ := p.Attr(nsW14, "paraId")
			n := commentAround(p)
			return strings.EqualFold(v, id) && !n.IsZero() && n != c.node && (&Comment{c.d, c.part, n}).lastParagraph() == p
		})
		if p.IsZero() {
			return nil, false
		}
		if !ambiguous {
			return &Comment{c.d, c.part, commentAround(p)}, true
		}
	}
	for _, other := range c.d.Comments() {
		if strings.EqualFold(other.paraID(), id) && other.node != c.node {
			return other, true
		}
	}
	return nil, false
}

// SetDone marks the comment as resolved or open again.
func (c *Comment) SetDone(done bool) error {
	e, err := c.ensureExtended()
	if err != nil {
		return err
	}
	v := "0"
	if done {
		v = "1"
	}
	return e.SetAttr(nsW15, "done", v)
}

// newParaID returns an id no paragraph of the comments uses. It is below
// 0x80000000, as [MS-DOCX] asks of w14:paraId, and depends only on the
// document.
func (d *Document) newParaID() (string, error) {
	x, err := d.index()
	if err != nil {
		return "", err
	}
	s := strings.ToUpper(strconv.FormatUint(max(x.para, 0x10000000)+1, 16))
	return strings.Repeat("0", 8-len(s)) + s, nil
}

// ensureExtended returns the comment's entry of the commentsExtended part,
// creating what is missing.
func (c *Comment) ensureExtended() (markup.Node, error) {
	id := c.paraID()
	if id == "" {
		var err error
		if id, err = c.d.newParaID(); err != nil {
			return markup.Node{}, err
		}
		if c.lastParagraph().IsZero() {
			if _, err := c.Story().AddParagraph(""); err != nil {
				return markup.Node{}, err
			}
		}
		if err := c.setParaID(id); err != nil {
			return markup.Node{}, err
		}
	}
	root := c.d.extension(relCommentsExtended)
	if root.IsZero() {
		rels, err := c.d.main.Relationships()
		if err != nil {
			return markup.Node{}, err
		}
		dir := c.d.main.Name()[:strings.LastIndexByte(c.d.main.Name(), '/')+1]
		name := dir + "commentsExtended.xml"
		for i := 1; c.d.pkg.Part(name) != nil; i++ {
			name = dir + "commentsExtended" + itoa(i) + ".xml"
		}
		data := xmlHeader + `<w15:commentsEx xmlns:w15="` + nsW15 + `" xmlns:mc="` + nsMC + `" mc:Ignorable="w15"/>`
		p, err := c.d.pkg.Add(name, ctBase+"commentsExtended+xml", []byte(data))
		if err != nil {
			return markup.Node{}, err
		}
		rels.Add(relCommentsExtended, p)
		if root = c.d.root(p, ""); root.IsZero() {
			return root, invalid("docx.part-unreadable", "the new comments part cannot be read")
		}
	}
	if e := c.d.entry(root, nsW15, "paraId", id); !e.IsZero() {
		return e, nil
	}
	prefix, ok := root.LookupPrefix(nsW15)
	if !ok || prefix == "" {
		return markup.Node{}, invalid("docx.comments-extended", "the extended comments part has no prefix for its namespace")
	}
	return root.AppendXML("<" + prefix + ":commentEx " + prefix + `:paraId="` + id + `" ` + prefix + `:done="0"/>`)
}

// Range returns the places where the commented content begins and ends. It
// reports false for a comment without a range.
func (c *Comment) Range() (from, to Position, ok bool) {
	s, start, end := c.markers()
	if start.IsZero() || end.IsZero() {
		return Position{}, Position{}, false
	}
	return c.d.span(s.part, s.node, start, end)
}

// AnchorText returns the commented text, "" if the comment has no range.
func (c *Comment) AnchorText() string {
	s, start, end := c.markers()
	if start.IsZero() || end.IsZero() {
		return ""
	}
	return c.d.textBetween(s.node, start, end)
}

func (c *Comment) markers() (story *Story, start, end markup.Node) {
	x, err := c.d.index()
	if err != nil {
		return nil, start, end
	}
	id := attrS(c.node, "id")
	marker := func(kind itemKind) (markup.Node, bool) {
		return x.find(itemKey{kind: kind, value: id}, func(n markup.Node) bool {
			return attrS(n, "id") == id && inStory(n) && x.storyAt(c.d, n).kind != CommentStory
		})
	}
	start, manyStarts := marker(itemRangeStart)
	end, manyEnds := marker(itemRangeEnd)
	switch {
	case !manyStarts && !manyEnds && !end.IsZero():
		return x.storyAt(c.d, end), start, end
	case !manyStarts && !manyEnds && !start.IsZero():
		return x.storyAt(c.d, start), start, end
	case !manyStarts && !manyEnds:
		return nil, start, end
	}
	// Markers that share an id are told apart by reading the stories in order.
	start, end = markup.Node{}, markup.Node{}
	stories, err := c.d.Stories()
	if err != nil {
		return nil, start, end
	}
	for _, s := range stories {
		if s.kind == CommentStory {
			continue
		}
		for n := range s.node.Descendants() {
			switch wName(n) {
			case "commentRangeStart":
				if attrS(n, "id") == id {
					story, start = s, n
				}
			case "commentRangeEnd":
				if attrS(n, "id") == id {
					return s, start, n
				}
			}
		}
	}
	return story, start, end
}

// AddComment comments on the content between two places. Line feeds in text
// separate paragraphs.
func (d *Document) AddComment(from, to Position, info CommentInfo, text string) (*Comment, error) {
	id, err := d.maxMarkID()
	if err != nil {
		return nil, err
	}
	id++
	c, ref, err := d.newComment(id, info, text)
	if err != nil {
		return nil, err
	}
	_, end, err := addRange(from, to, "commentRangeStart", "commentRangeEnd", itoa(id))
	if err != nil {
		return nil, err
	}
	if _, err := end.InsertXMLAfter(commentReference(writer(end), ref, id)); err != nil {
		return nil, err
	}
	return c, nil
}

// AddComment comments on the whole paragraph; see [Document.AddComment].
func (p Paragraph) AddComment(info CommentInfo, text string) (*Comment, error) {
	return p.d.AddComment(Position{p, 0}, p.end(), info, text)
}

func commentReference(t tag, style string, id int) string {
	return t.el("r", t.el("rPr", t.el("rStyle", "", "val", style))+t.el("commentReference", "", "id", itoa(id)))
}

// newComment adds the comment element and returns the id of the style of
// reference marks.
func (d *Document) newComment(id int, info CommentInfo, text string) (*Comment, string, error) {
	var part *opc.Part
	var root markup.Node
	if part = d.related("comments"); part != nil {
		if root = d.root(part, "comments"); root.IsZero() {
			return nil, "", invalid("docx.part-unreadable", "the comments part cannot be read")
		}
	} else {
		var err error
		if root, err = d.ensurePart("comments", ""); err != nil {
			return nil, "", err
		}
		part = d.related("comments")
	}
	textStyle, err := d.Styles().AddBuiltIn("annotation text")
	if err != nil {
		return nil, "", err
	}
	refStyle, err := d.Styles().AddBuiltIn("annotation reference")
	if err != nil {
		return nil, "", err
	}
	paraID, err := d.newParaID()
	if err != nil {
		return nil, "", err
	}
	t := writer(root)
	var body strings.Builder
	for i, line := range strings.Split(text, "\n") {
		inner := t.el("pPr", t.el("pStyle", "", "val", textStyle.ID))
		if i == 0 {
			inner += t.el("r", t.el("rPr", t.el("rStyle", "", "val", refStyle.ID))+t.el("annotationRef", ""))
		}
		if line != "" {
			inner += t.el("r", t.runContent(line, "t"))
		}
		body.WriteString(t.el("p", inner))
	}
	a := []string{"id", itoa(id), "author", info.Author}
	if !info.Date.IsZero() {
		a = append(a, "date", info.Date.UTC().Format(dateLayout))
	}
	if info.Initials != "" {
		a = append(a, "initials", info.Initials)
	}
	n, err := root.AppendXML(t.el("comment", body.String(), a...))
	if err != nil {
		return nil, "", err
	}
	c := &Comment{d, part, n}
	if err := c.setParaID(paraID); err != nil {
		return nil, "", err
	}
	return c, refStyle.ID, nil
}

// Reply adds a reply to the comment's thread, on the same content.
func (c *Comment) Reply(info CommentInfo, text string) (*Comment, error) {
	// Word threads are one level deep: a reply to a reply joins the thread.
	root := c
	if p, ok := c.Parent(); ok {
		root = p
	}
	parent, err := root.ensureExtended()
	if err != nil {
		return nil, err
	}
	if _, ok := parent.Attr(nsW15, "done"); !ok {
		if err := parent.SetAttr(nsW15, "done", "0"); err != nil {
			return nil, err
		}
	}
	id, err := c.d.maxMarkID()
	if err != nil {
		return nil, err
	}
	id++
	reply, style, err := c.d.newComment(id, info, text)
	if err != nil {
		return nil, err
	}
	e, err := reply.ensureExtended()
	if err != nil {
		return nil, err
	}
	if err := e.SetAttr(nsW15, "paraIdParent", root.paraID()); err != nil {
		return nil, err
	}
	x, err := c.d.index()
	if err != nil {
		return nil, err
	}
	old := attrS(root.node, "id")
	last := func(kind itemKind) (found markup.Node) {
		for _, n := range x.elements[itemKey{kind: kind, value: old}] {
			if attrS(n, "id") == old && inStory(n) && x.storyAt(c.d, n).kind != CommentStory {
				found = n
			}
		}
		return found
	}
	start, end, ref := last(itemRangeStart), last(itemRangeEnd), last(itemReference)
	if !ref.IsZero() {
		ref = ref.Parent()
	}
	if ref.IsZero() {
		return reply, nil
	}
	t := writer(ref)
	if !start.IsZero() {
		if _, err := start.InsertXMLAfter(t.el("commentRangeStart", "", "id", itoa(id))); err != nil {
			return nil, err
		}
	}
	mark, err := ref.InsertXMLAfter(commentReference(t, style, id))
	if err != nil {
		return nil, err
	}
	if !end.IsZero() {
		_, err = mark.InsertXMLBefore(t.el("commentRangeEnd", "", "id", itoa(id)))
	}
	return reply, err
}

// Remove deletes the comment, its replies, its reference marks and its ranges.
func (c *Comment) Remove() error { return c.d.dropComments([]string{attrS(c.node, "id")}, nil) }

// dropComments removes the comments with the ids, and their replies. Markers
// inside leaving are left to the caller, who is removing them.
func (d *Document) dropComments(ids []string, leaving []markup.Node) error {
	all := d.Comments()
	paraIDs := make([]string, len(all))
	for i, c := range all {
		paraIDs[i] = c.paraID()
	}
	extended := d.extension(relCommentsExtended)
	gone := map[string]bool{}
	for _, id := range ids {
		gone[id] = true
	}
	removed := map[string]bool{} // paragraph ids
	for i, c := range all {
		if gone[attrS(c.node, "id")] && paraIDs[i] != "" {
			removed[paraIDs[i]] = true
		}
	}
	for i, c := range all {
		if v, ok := d.entry(extended, nsW15, "paraId", paraIDs[i]).Attr(nsW15, "paraIdParent"); ok && removed[strings.ToUpper(v)] {
			gone[attrS(c.node, "id")] = true
		}
	}
	stories, err := d.Stories()
	if err != nil {
		return err
	}
	var marks []markup.Node
	for _, s := range stories {
		if s.kind == CommentStory {
			continue
		}
		for n := range s.node.Descendants() {
			switch wName(n) {
			case "commentRangeStart", "commentRangeEnd", "commentReference":
				if gone[attrS(n, "id")] && !within(n, leaving) {
					marks = append(marks, n)
				}
			}
		}
	}
	if err := dropItems(marks); err != nil {
		return err
	}
	ids16 := d.extension(relCommentsIDs)
	extensible := d.extension(relCommentsExtensible)
	for i, c := range all {
		if !gone[attrS(c.node, "id")] {
			continue
		}
		if e := d.entry(extended, nsW15, "paraId", paraIDs[i]); !e.IsZero() {
			if err := e.Remove(); err != nil {
				return err
			}
		}
		if e := d.entry(ids16, nsW16cid, "paraId", paraIDs[i]); !e.IsZero() {
			durable, _ := e.Attr(nsW16cid, "durableId")
			if x := d.entry(extensible, nsW16cex, "durableId", durable); !x.IsZero() {
				if err := x.Remove(); err != nil {
					return err
				}
			}
			if err := e.Remove(); err != nil {
				return err
			}
		}
		if err := c.node.Remove(); err != nil {
			return err
		}
	}
	return nil
}
