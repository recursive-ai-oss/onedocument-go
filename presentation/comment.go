package presentation

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// Comment is a comment on a slide, or a reply to one.
type Comment struct {
	// ID tells the comments of a slide apart. It is set by [Slide.Comments].
	ID     string
	Author string
	// Initials are taken from the author's name when a comment is added
	// without them.
	Initials string
	Text     string
	// Time is when the comment was made; the zero time is not written.
	Time time.Time
	// X and Y place the marker of the comment on the slide, as stored.
	X, Y int64
	// Modern is set on the threaded comments of PowerPoint 2019 and later
	// ([MS-PPTX] 2.18), which alone have replies and a status.
	Modern  bool
	Status  string // "" (active), "resolved" or "closed"
	Replies []Comment
}

type author struct{ name, initials string }

func (p *Presentation) authors(rel, ns, list string) (markup.Node, map[string]author) {
	root, _ := p.root(p.related(p.main, rel), ns, list)
	m := map[string]author{}
	for e := range root.Elements() {
		m[attr(e, "id")] = author{attr(e, "name"), attr(e, "initials")}
	}
	return root, m
}

func parseTime(s string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func modernText(n markup.Node) string {
	var b textBuffer
	b.body(n.Child(nsP188, "txBody"))
	return strings.ReplaceAll(strings.TrimSuffix(string(b.text), "\n"), "\v", "\n")
}

// Comments returns the comments of the slide, the older kind first.
func (s *Slide) Comments() []Comment {
	var out []Comment
	if root, _ := s.p.root(s.p.related(s.part, relComments), nsP, "cmLst"); !root.IsZero() {
		_, authors := s.p.authors(relAuthors, nsP, "cmAuthorLst")
		for e := range root.Elements() {
			if !e.Is(nsP, "cm") {
				continue
			}
			a := authors[attr(e, "authorId")]
			pos := e.Child(nsP, "pos")
			out = append(out, Comment{
				ID: attr(e, "authorId") + ":" + attr(e, "idx"), Author: a.name, Initials: a.initials,
				Text: e.Child(nsP, "text").Text(), Time: parseTime(attr(e, "dt")),
				X: intAttr(pos, "x", 0), Y: intAttr(pos, "y", 0),
			})
		}
	}
	if root, _ := s.p.root(s.p.related(s.part, relModernComments), nsP188, "cmLst"); !root.IsZero() {
		_, authors := s.p.authors(relModernAuthors, nsP188, "authorLst")
		read := func(e markup.Node) Comment {
			a := authors[attr(e, "authorId")]
			pos := e.Child(nsP188, "pos")
			return Comment{
				ID: attr(e, "id"), Author: a.name, Initials: a.initials, Text: modernText(e),
				Time: parseTime(attr(e, "created")), X: intAttr(pos, "x", 0), Y: intAttr(pos, "y", 0),
				Modern: true, Status: attr(e, "status"),
			}
		}
		for e := range root.Elements() {
			if !e.Is(nsP188, "cm") {
				continue
			}
			c := read(e)
			if c.Status == "active" {
				c.Status = ""
			}
			for r := range e.Child(nsP188, "replyLst").Elements() {
				c.Replies = append(c.Replies, read(r))
			}
			out = append(out, c)
		}
	}
	return out
}

func initials(c Comment) string {
	if c.Initials != "" {
		return c.Initials
	}
	var s string
	for _, word := range strings.Fields(c.Author) {
		s += string([]rune(word)[:1])
	}
	return s
}

// authorPart returns the list of authors, making it if there is none.
func (p *Presentation) authorPart(rel, ns, prefix, list, name, contentType string) (markup.Node, error) {
	if part := p.related(p.main, rel); part != nil {
		return p.root(part, ns, list)
	}
	data := xmlDeclaration + "<" + prefix + ":" + list + " xmlns:" + prefix + `="` + p.namespace(ns) + `"/>`
	part, err := p.pkg.Add(p.nextName(p.dir()+name), contentType, []byte(data))
	if err != nil {
		return markup.Node{}, err
	}
	rels, err := p.main.Relationships()
	if err != nil {
		return markup.Node{}, err
	}
	rels.Add(p.relType(rel), part)
	return p.root(part, ns, list)
}

// legacyAuthor returns the author element with the name and initials, adding it
// if need be.
func (p *Presentation) legacyAuthor(name, initials string) (markup.Node, error) {
	list, err := p.authorPart(relAuthors, nsP, "p", "cmAuthorLst", "/commentAuthors.xml", ctAuthors)
	if err != nil {
		return markup.Node{}, err
	}
	id := int64(0)
	for e := range list.Elements() {
		if attr(e, "name") == name && attr(e, "initials") == initials {
			return e, nil
		}
		id = max(id, intAttr(e, "id", -1)+1)
	}
	return p.appendTo(list, fmt.Sprintf(`<p:cmAuthor id="%d" name="%s" initials="%s" lastIdx="0" clrIdx="%d"/>`,
		id, markup.Escape(name), markup.Escape(initials), id))
}

// nextIndex takes the next comment number of an author.
func nextIndex(a markup.Node) (string, error) {
	idx := strconv.FormatInt(intAttr(a, "lastIdx", 0)+1, 10)
	return idx, a.SetAttr("", "lastIdx", idx)
}

// commentPart returns the root of the comment part of a slide, making the part
// if there is none.
func (s *Slide) commentPart(rel, ns, prefix, name, contentType string) (markup.Node, error) {
	if part := s.p.related(s.part, rel); part != nil {
		return s.p.root(part, ns, "cmLst")
	}
	p := s.p
	data := xmlDeclaration + "<" + prefix + ":cmLst xmlns:" + prefix + `="` + p.namespace(ns) + `" xmlns:a="` + p.namespace(nsA) + `"/>`
	part, err := p.pkg.Add(p.nextName(p.dir()+name), contentType, []byte(data))
	if err != nil {
		return markup.Node{}, err
	}
	rels, err := s.part.Relationships()
	if err != nil {
		return markup.Node{}, err
	}
	rels.Add(p.relType(rel), part)
	return p.root(part, ns, "cmLst")
}

// AddComment adds a comment to the slide, in the threaded form when the
// presentation already uses it and in the older form, which every PowerPoint
// reads, otherwise. Replies and Status are written in the threaded form only.
func (s *Slide) AddComment(c Comment) error {
	if err := s.editable(); err != nil {
		return err
	}
	if c.Author == "" {
		return s.p.invalid("pptx.comment-author", "a comment needs an author")
	}
	if s.p.related(s.p.main, relModernAuthors) != nil {
		return s.addModern(c)
	}
	if len(c.Replies) > 0 || c.Status != "" {
		return s.p.invalid("pptx.comment-form", "the presentation uses comments without replies or status")
	}
	a, err := s.p.legacyAuthor(c.Author, initials(c))
	if err != nil {
		return err
	}
	idx, err := nextIndex(a)
	if err != nil {
		return err
	}
	list, err := s.commentPart(relComments, nsP, "p", "/comments/comment1.xml", ctComments)
	if err != nil {
		return err
	}
	dt := ""
	if !c.Time.IsZero() {
		dt = ` dt="` + c.Time.UTC().Format("2006-01-02T15:04:05.000") + `"`
	}
	_, err = s.p.appendTo(list, fmt.Sprintf(`<p:cm authorId="%s"%s idx="%s"><p:pos x="%d" y="%d"/><p:text>%s</p:text></p:cm>`,
		attr(a, "id"), dt, idx, c.X, c.Y, markup.Escape(c.Text)))
	return err
}

func (p *Presentation) modernAuthor(c Comment) (string, error) {
	list, err := p.authorPart(relModernAuthors, nsP188, "p188", "authorLst", "/authors.xml", ctModernAuthors)
	if err != nil {
		return "", err
	}
	for e := range list.Elements() {
		if attr(e, "name") == c.Author {
			return attr(e, "id"), nil
		}
	}
	id := guid("author", c.Author)
	_, err = list.AppendXML(fmt.Sprintf(`<p188:author xmlns:p188="%s" id="%s" name="%s" initials="%s" userId="%s" providerId="None"/>`,
		nsP188, id, markup.Escape(c.Author), markup.Escape(initials(c)), markup.Escape(c.Author)))
	return id, err
}

func modernBody(text string) string {
	s := "<p188:txBody><a:bodyPr/><a:lstStyle/>"
	for line := range strings.SplitSeq(text, "\n") {
		s += "<a:p><a:r><a:t>" + markup.Escape(line) + "</a:t></a:r></a:p>"
	}
	return s + "</p188:txBody>"
}

func (s *Slide) addModern(c Comment) error {
	if c.Status != "" && c.Status != "resolved" && c.Status != "closed" {
		return s.p.invalid("pptx.comment-status", "not a comment status: "+c.Status)
	}
	list, err := s.commentPart(relModernComments, nsP188, "p188", "/comments/modernComment_1.xml", ctModern)
	if err != nil {
		return err
	}
	identity := func(c Comment, n int) (string, error) {
		a, err := s.p.modernAuthor(c)
		if err != nil {
			return "", err
		}
		t := c.Time
		if t.IsZero() {
			t = time.Unix(0, 0)
		}
		return fmt.Sprintf(`id="%s" authorId="%s" created="%s"`, guid("comment", s.part.Name(), n, c.Author, c.Text, t.UnixNano()),
			a, t.UTC().Format("2006-01-02T15:04:05.000")), nil
	}
	n := 0
	for range list.Descendants() {
		n++
	}
	id, err := identity(c, n)
	if err != nil {
		return err
	}
	if c.Status != "" {
		id += ` status="` + c.Status + `"`
	}
	moniker := `<pc:sldMkLst xmlns:pc="` + nsPC + `"><pc:docMk/><pc:sldMk sldId="` + strconv.FormatUint(uint64(s.ID()), 10) + `"`
	if cid := s.creationID(); cid != "" {
		moniker += ` cId="` + markup.Escape(cid) + `"`
	} else {
		moniker += ` cId="0"`
	}
	fragment := `<p188:cm xmlns:p188="` + nsP188 + `" ` + id + ">" + moniker + "/></pc:sldMkLst>" +
		fmt.Sprintf(`<p188:pos x="%d" y="%d"/>`, c.X, c.Y)
	if len(c.Replies) > 0 {
		fragment += "<p188:replyLst>"
		for i, r := range c.Replies {
			rid, err := identity(r, n+i+1)
			if err != nil {
				return err
			}
			fragment += "<p188:reply " + rid + ">" + modernBody(r.Text) + "</p188:reply>"
		}
		fragment += "</p188:replyLst>"
	}
	_, err = s.p.appendTo(list, fragment+modernBody(c.Text)+"</p188:cm>")
	return err
}

// RemoveComment removes the comment with the ID, with its replies.
func (s *Slide) RemoveComment(id string) error {
	if err := s.editable(); err != nil {
		return err
	}
	for _, kind := range []struct{ rel, ns string }{{relComments, nsP}, {relModernComments, nsP188}} {
		part := s.p.related(s.part, kind.rel)
		root, _ := s.p.root(part, kind.ns, "cmLst")
		for e := range root.Elements() {
			if kind.ns == nsP && attr(e, "authorId")+":"+attr(e, "idx") != id || kind.ns == nsP188 && attr(e, "id") != id {
				continue
			}
			if err := e.Remove(); err != nil {
				return err
			}
			if root.FirstElement().IsZero() {
				return s.p.detach(s.part, part)
			}
			return nil
		}
	}
	return s.p.invalid("pptx.comment-not-found", "the slide has no comment "+id)
}

// detach removes a part and the relationships of its owner to it.
func (p *Presentation) detach(owner, part *opc.Part) error {
	if err := p.unlink(owner, part); err != nil {
		return err
	}
	p.drop(part)
	return nil
}

// adoptAuthors gives the comments of a slide copied from src authors of this
// presentation, and numbers of their own.
func (p *Presentation) adoptAuthors(src *Presentation, slide *opc.Part) error {
	if root, _ := p.root(p.related(slide, relComments), nsP, "cmLst"); !root.IsZero() {
		_, authors := src.authors(relAuthors, nsP, "cmAuthorLst")
		for e := range root.Elements() {
			if !e.Is(nsP, "cm") {
				continue
			}
			who := authors[attr(e, "authorId")]
			a, err := p.legacyAuthor(who.name, who.initials)
			if err != nil {
				return err
			}
			idx, err := nextIndex(a)
			if err != nil {
				return err
			}
			if err := e.SetAttr("", "authorId", attr(a, "id")); err != nil {
				return err
			}
			if err := e.SetAttr("", "idx", idx); err != nil {
				return err
			}
		}
	}
	root, _ := p.root(p.related(slide, relModernComments), nsP188, "cmLst")
	if src == p || root.IsZero() {
		return nil
	}
	var ids []string
	for n := range root.Descendants() {
		if id := attr(n, "authorId"); id != "" && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	from, _ := src.authors(relModernAuthors, nsP188, "authorLst")
	for _, id := range ids {
		for e := range from.Elements() {
			if attr(e, "id") != id {
				continue
			}
			list, err := p.authorPart(relModernAuthors, nsP188, "p188", "authorLst", "/authors.xml", ctModernAuthors)
			if err != nil {
				return err
			}
			if _, known := func() (markup.Node, bool) {
				for o := range list.Elements() {
					if attr(o, "id") == id {
						return o, true
					}
				}
				return markup.Node{}, false
			}(); !known {
				_, err = list.AppendXML(fmt.Sprintf(`<p188:author xmlns:p188="%s" id="%s" name="%s" initials="%s" userId="%s" providerId="%s"/>`,
					nsP188, markup.Escape(id), markup.Escape(attr(e, "name")), markup.Escape(attr(e, "initials")),
					markup.Escape(attr(e, "userId")), markup.Escape(attr(e, "providerId"))))
				if err != nil {
					return err
				}
			}
		}
	}
	return nil
}
