package presentation

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/drawing"
	"recursiveai.org/go/onedocument/markup"
	"recursiveai.org/go/onedocument/opc"
)

// copier copies parts with what they depend on, within a presentation or from
// one into another. Parts are copied from a list rather than by recursion, as
// the chain of relationships is as long as the input makes it.
type copier struct {
	dst, src *Presentation
	copies   map[*opc.Part]*opc.Part
	queue    []*opc.Part // originals whose relationships are still to be copied
	media    map[[32]byte]*opc.Part
}

func newCopier(dst, src *Presentation) *copier {
	return &copier{dst: dst, src: src, copies: map[*opc.Part]*opc.Part{}}
}

// copy makes a new part with the content of part. Its relationships follow when
// the copier runs.
func (c *copier) copy(part *opc.Part) (*opc.Part, error) {
	if n := c.copies[part]; n != nil {
		return n, nil
	}
	data, err := part.Data()
	if err != nil {
		return nil, err
	}
	n, err := c.dst.pkg.Add(c.dst.nextName(part.Name()), part.ContentType(), data)
	if err != nil {
		return nil, err
	}
	c.copies[part] = n
	c.queue = append(c.queue, part)
	return n, nil
}

// link adds a relationship to a part under a given id.
func link(rels *opc.Relationships, id, typ string, target *opc.Part) {
	r := rels.Add(typ, target)
	rels.Remove(r.ID)
	r.ID = id
	rels.Set(r)
}

// shared lists what a copy of a slide points at rather than copies.
var shared = []string{
	relImage, relHyperlink, relLayout, relMaster, relNotesMaster, relHandoutMaster, relTheme,
	relVideo, relAudio, relMedia, relHDPhoto, relFont, relSlide,
}

func (c *copier) run() error {
	for len(c.queue) > 0 {
		orig := c.queue[0]
		c.queue = c.queue[1:]
		from, err := orig.Relationships()
		if err != nil {
			return err
		}
		to, err := c.copies[orig].Relationships()
		if err != nil {
			return err
		}
		var dead []string
		for rel := range from.All() {
			target := from.Part(rel)
			if rel.External || target == nil {
				to.Set(rel)
				continue
			}
			typ := markup.Canonical(rel.Type)
			n := c.copies[target]
			switch {
			case n != nil:
			case c.dst == c.src:
				if slices.Contains(shared, typ) {
					n = target
				} else if n, err = c.copy(target); err != nil {
					return err
				}
			case typ == relSlide:
				// A link to a slide that stays behind.
				dead = append(dead, rel.ID)
				continue
			case typ == relNotesMaster:
				if n, err = c.notesMaster(target); err != nil {
					return err
				}
			case typ == relImage || typ == relVideo || typ == relAudio || typ == relMedia || typ == relHDPhoto:
				if n, err = c.medium(target); err != nil {
					return err
				}
			default:
				if n, err = c.copy(target); err != nil {
					return err
				}
			}
			link(to, rel.ID, rel.Type, n)
		}
		if err := c.dropLinks(c.copies[orig], dead); err != nil {
			return err
		}
	}
	return nil
}

// dropLinks removes the hyperlinks that use relationships a copy did not get.
func (c *copier) dropLinks(part *opc.Part, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	d, err := c.dst.xml(part)
	if err != nil {
		return err
	}
	var links []markup.Node
	for n := range d.Root().Descendants() {
		if (n.Is(nsA, "hlinkClick") || n.Is(nsA, "hlinkHover") || n.Is(nsA, "hlinkMouseOver")) && slices.Contains(ids, relID(n)) {
			links = append(links, n)
		}
	}
	for _, n := range links {
		if err := n.Remove(); err != nil {
			return err
		}
	}
	return nil
}

func mediumKey(part *opc.Part) ([32]byte, error) {
	data, err := part.Data()
	if err != nil {
		return [32]byte{}, err
	}
	h := sha256.New()
	h.Write([]byte(part.ContentType() + "\x00"))
	h.Write(data)
	return [32]byte(h.Sum(nil)), nil
}

// medium returns the picture, sound or film of the destination with the same
// content, or a copy.
func (c *copier) medium(part *opc.Part) (*opc.Part, error) {
	if c.media == nil {
		c.media = map[[32]byte]*opc.Part{}
		for q := range c.dst.pkg.Parts() {
			ct := q.ContentType()
			if strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "video/") {
				if k, err := mediumKey(q); err == nil {
					c.media[k] = q
				}
			}
		}
	}
	k, err := mediumKey(part)
	if err != nil {
		return nil, err
	}
	if q := c.media[k]; q != nil {
		c.copies[part] = q
		return q, nil
	}
	q, err := c.copy(part)
	if err == nil {
		c.media[k] = q
	}
	return q, err
}

// notesMaster returns the notes master of the destination, which there is only
// one of, or copies the source's.
func (c *copier) notesMaster(part *opc.Part) (*opc.Part, error) {
	if m := c.dst.NotesMaster(); m != nil {
		c.copies[part] = m.part
		return m.part, nil
	}
	n, err := c.copy(part)
	if err != nil {
		return nil, err
	}
	return n, c.dst.listNotesMaster(n)
}

// listNotesMaster makes a part the notes master of the presentation.
func (p *Presentation) listNotesMaster(part *opc.Part) error {
	rels, err := p.main.Relationships()
	if err != nil {
		return err
	}
	rel := rels.Add(p.relType(relNotesMaster), part)
	list, err := p.ensureChild(p.Node(), nsP, "p", "notesMasterIdLst", presentationOrder)
	if err != nil {
		return err
	}
	n, err := p.appendTo(list, "<p:notesMasterId/>")
	if err != nil {
		return err
	}
	return p.setRelID(n, rel.ID)
}

// renewCreationID gives the copy of a slide its own p14:creationId, derived
// from the old one and the new name so that the same edit gives the same bytes.
func (s *Slide) renewCreationID() error {
	if n := s.Notes(); n != nil {
		if err := renewCreationID(n.surface); err != nil {
			return err
		}
	}
	return renewCreationID(s.surface)
}

func renewCreationID(s *surface) error {
	for ext := range s.Node().Child(nsP, "extLst").Elements() {
		if n := ext.Child(nsP14, "creationId"); !n.IsZero() {
			h := sha256.Sum256([]byte(attr(n, "val") + " " + s.part.Name()))
			return n.SetAttr("", "val", strconv.FormatUint(uint64(binary.BigEndian.Uint32(h[:])), 10))
		}
	}
	return nil
}

// retarget points the modern comments of a copied slide at the copy, which
// their monikers name by slide id and creation id ([MS-PPTX] 2.18).
func (s *Slide) retarget() error {
	part := s.p.related(s.part, relModernComments)
	if part == nil {
		return nil
	}
	root, err := s.p.root(part, nsP188, "cmLst")
	if err != nil {
		return nil // kept as it is; the defect is recorded
	}
	var monikers []markup.Node
	for n := range root.Descendants() {
		if n.Is(nsPC, "sldMk") {
			monikers = append(monikers, n)
		}
	}
	for _, n := range monikers {
		if err := n.SetAttr("", "sldId", strconv.FormatUint(uint64(s.ID()), 10)); err != nil {
			return err
		}
		if id := s.creationID(); id != "" {
			if err := n.SetAttr("", "cId", id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Slide) creationID() string {
	for ext := range s.Node().Child(nsP, "extLst").Elements() {
		if n := ext.Child(nsP14, "creationId"); !n.IsZero() {
			return attr(n, "val")
		}
	}
	return ""
}

// CopySlide adds a copy of a slide after it, in the same section. The copy
// shares the layout, pictures and media of the original, and has its own notes,
// comments, charts, diagrams and embedded objects.
func (p *Presentation) CopySlide(s *Slide) (_ *Slide, failed error) {
	if err := p.own(s); err != nil {
		return nil, err
	}
	if err := s.Load(); err != nil {
		return nil, err
	}
	defer p.undoOnError(&failed)()
	c := newCopier(p, p)
	part, err := c.copy(s.part)
	if err != nil {
		return nil, err
	}
	if err := c.run(); err != nil {
		return nil, err
	}
	n, err := p.listPart(part, s.Index()+1)
	if err != nil {
		return nil, err
	}
	if err := p.adoptAuthors(p, part); err != nil {
		return nil, err
	}
	if err := n.renewCreationID(); err != nil {
		return nil, err
	}
	return n, n.retarget()
}

// undoOnError is deferred, with the function it returns, around an operation
// that adds parts: if the operation fails, the parts it added, the
// relationships of the presentation part to them and the edits to the parts
// that were there are taken back.
func (p *Presentation) undoOnError(failed *error) func() {
	p.flush()
	before := map[*opc.Part]bool{}
	for part := range p.pkg.Parts() {
		before[part] = true
	}
	ids := map[string]bool{}
	if rels, err := p.main.Relationships(); err == nil {
		for rel := range rels.All() {
			ids[rel.ID] = true
		}
	}
	return func() {
		if *failed == nil {
			return
		}
		var added []*opc.Part
		for part := range p.pkg.Parts() {
			if !before[part] {
				added = append(added, part)
			}
		}
		for _, part := range added {
			p.drop(part)
		}
		if rels, err := p.main.Relationships(); err == nil {
			var loose []string
			for rel := range rels.All() {
				if !ids[rel.ID] {
					loose = append(loose, rel.ID)
				}
			}
			for _, id := range loose {
				rels.Remove(id)
			}
		}
		p.mu.Lock()
		for part, c := range p.docs {
			// Edited since the flush above: read it again when next used.
			if data, err := part.Data(); err == nil && c.doc != nil && !bytes.Equal(c.doc.Bytes(), data) {
				delete(p.docs, part)
			}
		}
		p.mu.Unlock()
		p.relist()
	}
}

// ImportSlide adds a copy of a slide of another presentation at the end, with
// what it depends on.
//
// With a nil layout the slide keeps its own appearance: its layout comes with
// it, along with that layout's master, the master's other layouts and theme,
// unless an identical master was imported or is there already. With a layout of
// this presentation the slide is put on that layout instead. Positions are not
// rescaled when the slide sizes differ. Links to other slides are dropped.
//
// A call that fails leaves the presentation as it was.
//
// Both presentations must be of the same conformance class, Transitional or
// Strict.
func (p *Presentation) ImportSlide(src *Slide, layout *Layout) (_ *Slide, failed error) {
	if src == nil || src.p == p {
		return nil, p.invalid("pptx.import-source", "the slide must be of another presentation; see CopySlide")
	}
	if err := src.editable(); err != nil {
		return nil, err
	}
	if layout != nil && (layout.p != p || p.pkg.Part(layout.part.Name()) != layout.part) {
		return nil, p.invalid("pptx.layout-not-found", "the layout is not one of this presentation")
	}
	if p.pkg.Strict() != src.p.pkg.Strict() {
		return nil, diag.NewError(diag.ErrUnsupported, "pptx.conformance-mismatch", diag.Location{},
			"slides cannot be moved between Strict and Transitional presentations")
	}
	src.p.flush()
	defer p.undoOnError(&failed)()
	c := newCopier(p, src.p)
	if from := src.Layout(); from != nil {
		if layout != nil {
			c.copies[from.part] = layout.part
		} else if err := c.design(from); err != nil {
			return nil, err
		}
	}
	part, err := c.copy(src.part)
	if err != nil {
		return nil, err
	}
	if err := c.run(); err != nil {
		return nil, err
	}
	if err := p.adoptAuthors(src.p, part); err != nil {
		return nil, err
	}
	if err := p.adoptTableStyles(src.p, part); err != nil {
		return nil, err
	}
	n, err := p.listPart(part, p.SlideCount())
	if err != nil {
		return nil, err
	}
	if err := n.renewCreationID(); err != nil {
		return nil, err
	}
	return n, n.retarget()
}

// masterKey is what makes two masters the same: their content apart from the
// list of layouts, whose ids differ from one presentation to the next, and
// their theme.
func masterKey(m *Master) string {
	var b []byte
	for c := range m.Node().Elements() {
		if !c.Is(nsP, "sldLayoutIdLst") {
			b = c.AppendTo(b)
		}
	}
	if t := m.ThemePart(); t != nil {
		data, _ := t.Data()
		b = append(b, data...)
		b = appendRelated(b, t)
	}
	b = appendRelated(b, m.part)
	h := sha256.Sum256(b)
	return string(h[:])
}

// appendRelated adds to a key what the relationships of a part point at, the
// layouts, master and theme apart: two designs may differ in a picture alone.
func appendRelated(b []byte, part *opc.Part) []byte {
	rels, err := part.Relationships()
	if err != nil {
		return b
	}
	for rel := range rels.All() {
		switch markup.Canonical(rel.Type) {
		case relLayout, relMaster, relTheme:
			continue
		}
		b = append(b, "\x00"+rel.ID+"\x00"...)
		if t := rels.Part(rel); t != nil {
			k, _ := mediumKey(t)
			b = append(b, k[:]...)
		} else {
			b = append(b, rel.Target...)
		}
	}
	return b
}

// design arranges for a layout of the source to have a counterpart in the
// destination: one that is already identical, or a copy of its master with all
// that goes with it.
func (c *copier) design(from *Layout) error {
	if err := from.Load(); err != nil {
		return err
	}
	master := from.Master()
	if master == nil {
		_, err := c.copy(from.part)
		return err
	}
	if err := master.Load(); err != nil {
		return err
	}
	key := masterKey(master)
	want := appendRelated(from.Node().XML(), from.part)
	for m := range c.dst.Masters() {
		if masterKey(m) != key {
			continue
		}
		for l := range m.Layouts() {
			if bytes.Equal(appendRelated(l.Node().XML(), l.part), want) {
				c.copies[from.part] = l.part
				return nil
			}
		}
	}
	part, err := c.copy(master.part)
	if err != nil {
		return err
	}
	if err := c.run(); err != nil {
		return err
	}
	return c.dst.listMaster(part)
}

// listMaster adds a copied master to the presentation. Masters and layouts draw
// their ids from one space, from 2^31 up (ECMA-376 Part 1, 19.7.16).
func (p *Presentation) listMaster(part *opc.Part) error {
	var next int64 = 1 << 31
	see := func(list markup.Node) {
		for e := range list.Elements() {
			next = max(next, intAttr(e, "id", 0)+1)
		}
	}
	see(p.Node().Child(nsP, "sldMasterIdLst"))
	for m := range p.Masters() {
		see(m.Node().Child(nsP, "sldLayoutIdLst"))
	}
	rels, err := p.main.Relationships()
	if err != nil {
		return err
	}
	rel := rels.Add(p.relType(relMaster), part)
	list, err := p.ensureChild(p.Node(), nsP, "p", "sldMasterIdLst", presentationOrder)
	if err != nil {
		return err
	}
	n, err := p.appendTo(list, fmt.Sprintf(`<p:sldMasterId id="%d"/>`, next))
	if err != nil {
		return err
	}
	if err := p.setRelID(n, rel.ID); err != nil {
		return err
	}
	root, err := p.root(part, nsP, "sldMaster")
	if err != nil {
		return err
	}
	for e := range root.Child(nsP, "sldLayoutIdLst").Elements() {
		next++
		if err := e.SetAttr("", "id", strconv.FormatInt(next, 10)); err != nil {
			return err
		}
	}
	return nil
}

// adoptTableStyles lists here the table styles that the tables of a slide
// copied from src use and that only src lists.
func (p *Presentation) adoptTableStyles(src *Presentation, slide *opc.Part) error {
	from, _ := src.root(src.related(src.main, relTableStyles), nsA, "tblStyleLst")
	to, _ := p.root(p.related(p.main, relTableStyles), nsA, "tblStyleLst")
	root, _ := p.root(slide, nsP, "sld")
	if from.IsZero() || to.IsZero() {
		return nil
	}
	var ids []string
	for n := range root.Descendants() {
		if n.Is(nsA, "tableStyleId") && !slices.Contains(ids, n.Text()) {
			ids = append(ids, n.Text())
		}
	}
	for _, id := range ids {
		if _, ok := (drawing.TableStyleList{Node: to}).Lookup(id); ok {
			continue
		}
		for style := range (drawing.TableStyleList{Node: from}).Styles() {
			if attr(style, "styleId") == id {
				if _, err := p.appendTo(to, string(style.XML())); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}
