package pptbin

import (
	"fmt"
	"strings"
	"time"

	"recursiveai.org/go/onedocument/diag"
	"recursiveai.org/go/onedocument/docprops"
	"recursiveai.org/go/onedocument/internal/officeart"
	"recursiveai.org/go/onedocument/ole/propset"
	"recursiveai.org/go/onedocument/opc"
)

// oleObject is an embedded or linked OLE object (2.10.27, 2.10.29).
type oleObject struct {
	persist      uint32
	linked       bool
	progID, name string
}

// readObjects reads the list of external objects (2.10.1) and the names of the
// custom shows.
func (c *conversion) readObjects() {
	for r := range officeart.Records(child(c.f.document, rtExObjList)) {
		switch r.Type {
		case rtHyperlink:
			if d := child(r.Data, rtHyperlinkAtom); len(d) >= 4 {
				c.links[le.Uint32(d)] = hyperlink{friendly: cstringAt(r.Data, 0), target: cstringAt(r.Data, 1), location: cstringAt(r.Data, 3)}
			}
		case rtExOleEmbed, rtExOleLink:
			// ExOleObjAtom (2.10.12).
			if d := child(r.Data, rtExOleObjAtom); len(d) >= 20 {
				c.objects[le.Uint32(d[8:])] = oleObject{persist: le.Uint32(d[16:]), linked: r.Type == rtExOleLink,
					name: cstringAt(r.Data, 1), progID: cstringAt(r.Data, 2)}
			}
		}
	}
	i := 0
	for r := range officeart.Records(c.namedShows()) {
		if r.Type == rtNamedShow {
			c.shows[cstringAt(r.Data, 0)] = i
			i++
		}
	}
}

// picture returns the relationship of a page to the picture with the index in
// the store, adding the part and the relationship when they are new. It is
// empty when there is no such picture.
func (c *conversion) picture(p *page, index int) (string, *opc.Part, error) {
	part, seen := c.media[index]
	if !seen {
		var record officeart.Record
		if index >= 1 && index <= len(c.blips) {
			e := c.blips[index-1]
			record = e.Blip
			if !e.Embedded && uint64(e.Offset) < uint64(len(c.f.pictures)) {
				record, _, _ = officeart.Next(c.f.pictures[e.Offset:])
			}
		}
		pic, ok, err := c.expand.Read(record)
		if err != nil || !ok {
			c.defect("ppt.picture", "a picture is missing or cannot be read")
			c.omit("ppt.pictures", "a picture that cannot be read is left out")
		} else if part = c.shared[&pic.Data[0]]; part == nil {
			c.images++
			part, err = c.add("/ppt/media/image"+itoa(c.images)+"."+pic.Extension, pic.ContentType, pic.Data)
			if err != nil {
				return "", nil, err
			}
			c.shared[&pic.Data[0]] = part
		}
		c.media[index] = part
	}
	if part == nil {
		return "", nil, nil
	}
	rid := p.images[part]
	if rid == "" {
		var err error
		if rid, err = c.relate(p.part, relImage, part); err != nil {
			return "", nil, err
		}
		p.images[part] = rid
	}
	return rid, part, nil
}

// embed adds the storage of an embedded object and relates the page to it.
func (c *conversion) embed(p *page, id uint32, data []byte) (string, error) {
	part := c.embeds[id]
	if part == nil {
		var err error
		if part, err = c.add("/ppt/embeddings/oleObject"+itoa(len(c.embeds)+1)+".bin", ctOLE, data); err != nil {
			return "", err
		}
		c.embeds[id] = part
	}
	return c.relate(p.part, relOLE, part)
}

// writeMacros carries the VBA project (2.4.11) into the presentation.
func (c *conversion) writeMacros(main *opc.Part) error {
	if c.f.vbaRef == 0 {
		return nil
	}
	data, err := c.f.storage(c.f.vbaRef)
	if err != nil || data == nil {
		c.defect("ppt.macros", "the VBA project cannot be read")
		c.omit("ppt.macros", "a VBA project that cannot be read is left out")
		return nil
	}
	part, err := c.add("/ppt/vbaProject.bin", ctVBA, data)
	if err != nil {
		return err
	}
	if _, err := c.relate(main, relVBA, part); err != nil {
		return err
	}
	return main.SetContentType(ctMacroMain)
}

// The bits of a HeadersFootersAtom (2.4.15.2).
const (
	hfDate = 1 << iota
	hfTodayDate
	hfUserDate
	hfNumber
	hfHeader
	hfFooter
)

type headerFooter struct {
	present              bool
	format               int
	flags                uint16
	date, header, footer string
}

func readHeaderFooter(b []byte) headerFooter {
	var h headerFooter
	if d := child(b, rtHFAtom); len(d) >= 4 {
		h.present, h.format, h.flags = true, int(le.Uint16(d)), le.Uint16(d[2:])
	}
	h.date, h.header, h.footer = cstringAt(b, 0), cstringAt(b, 1), cstringAt(b, 2)
	return h
}

// xml writes p:hf, which names what is not shown.
func (h headerFooter) xml() string {
	x := "<p:hf"
	for _, a := range []struct {
		name string
		flag uint16
	}{{"sldNum", hfNumber}, {"hdr", hfHeader}, {"ftr", hfFooter}, {"dt", hfDate}} {
		if h.flags&a.flag == 0 {
			x += " " + a.name + `="0"`
		}
	}
	return x + "/>"
}

// transitionXML writes the transition of a SlideShowSlideInfoAtom (2.6.6) and
// says whether the slide is hidden.
func (c *conversion) transitionXML(b []byte) (string, bool) {
	wait, sound := int(int32(le.Uint32(b))), le.Uint32(b[4:])
	direction, kind, flags, speed := int(b[8]), b[9], le.Uint16(b[10:]), 2
	if len(b) > 12 {
		speed = int(b[12])
	}
	hidden := flags&0x0004 != 0
	manual, auto := flags&0x0001 != 0, flags&0x0400 != 0
	if flags&0x0010 != 0 && sound != 0 {
		c.omit("ppt.transitions", "the sound of a transition is left out")
	}
	pick := func(names ...string) string {
		if direction < len(names) {
			return names[direction]
		}
		return names[0]
	}
	orient := func(tag, first, second string) string { return "<p:" + tag + ` dir="` + pick(first, second) + `"/>` }
	// The eight directions of cover and uncover, and the four of the rest.
	eight := []string{"l", "u", "r", "d", "lu", "ru", "ld", "rd"}
	var effect string
	switch kind {
	case 0:
		if direction == 1 {
			effect = `<p:cut thruBlk="1"/>`
		}
	case 1:
		effect = "<p:random/>"
	case 2:
		effect = orient("blinds", "vert", "horz")
	case 3:
		effect = orient("checker", "horz", "vert")
	case 4:
		effect = `<p:cover dir="` + pick(eight...) + `"/>`
	case 5:
		effect = "<p:dissolve/>"
	case 6:
		effect = `<p:fade thruBlk="1"/>`
	case 7:
		effect = `<p:pull dir="` + pick(eight...) + `"/>`
	case 8:
		effect = orient("randomBar", "horz", "vert")
	case 9:
		d := "lu"
		if direction >= 4 && direction < 8 {
			d = eight[direction]
		}
		effect = `<p:strips dir="` + d + `"/>`
	case 10:
		effect = `<p:wipe dir="` + pick(eight[:4]...) + `"/>`
	case 11:
		effect = orient("zoom", "out", "in")
	case 13:
		effect = `<p:split orient="` + []string{"horz", "vert"}[direction>>1&1] + `" dir="` + []string{"out", "in"}[direction&1] + `"/>`
	case 17:
		effect = "<p:diamond/>"
	case 18:
		effect = "<p:plus/>"
	case 19:
		effect = "<p:wedge/>"
	case 20:
		effect = `<p:push dir="` + pick(eight[:4]...) + `"/>`
	case 21:
		effect = orient("comb", "horz", "vert")
	case 22:
		effect = "<p:newsflash/>"
	case 23:
		effect = "<p:fade/>"
	case 26:
		effect = `<p:wheel spokes="` + itoa(max(min(direction, 8), 1)) + `"/>`
	case 27:
		effect = "<p:circle/>"
	default:
		c.omit("ppt.transitions", "a transition with no counterpart is left out")
	}
	// A cut that changes nothing is what a slide without a transition has.
	if effect == "" && !auto {
		return "", hidden
	}
	attrs := ""
	if speed == 0 {
		attrs = ` spd="slow"`
	} else if speed == 1 {
		attrs = ` spd="med"`
	}
	if !manual {
		attrs += ` advClick="0"`
	}
	if auto {
		attrs += ` advTm="` + itoa(max(min(wait, 86399000), 0)) + `"`
	}
	return "<p:transition" + attrs + ">" + effect + "</p:transition>", hidden
}

// animations reports the animations of the timing tree that PowerPoint 2002
// and later write (2.8.15).
func (c *conversion) animations(slide []byte) {
	tags := progTag(slide, "___PPT10")
	root := child(tags, rtTimeNode)
	// A slide without animations may still have the root and an empty main
	// sequence: what counts is a node inside a sequence, or a build.
	animated := child(tags, rtBuildList) != nil
	for r := range officeart.Records(root) {
		if r.Type == rtTimeNode {
			_, inside := officeart.Child(r.Data, rtTimeNode)
			animated = animated || inside
		}
	}
	if animated {
		c.omit("ppt.animations", "animations are not converted")
	}
}

type commentAuthor struct {
	name, initials string
	last           int
}

type commentAuthors struct{ list []commentAuthor }

// comments writes the comments of a slide (2.5.25).
func (c *conversion) comments(slide *opc.Part, i int, data []byte, authors *commentAuthors) error {
	var b strings.Builder
	for r := range officeart.Records(progTag(data, "___PPT10")) {
		if r.Type != rtComment10 {
			continue
		}
		name, text, initials := cstringAt(r.Data, 0), cstringAt(r.Data, 1), cstringAt(r.Data, 2)
		var atom [28]byte
		copy(atom[:], child(r.Data, rtComment10Atom))
		a := -1
		for j, x := range authors.list {
			if x.name == name && x.initials == initials {
				a = j
				break
			}
		}
		if a < 0 {
			// The search above is linear, so the authors are bounded.
			if len(authors.list) >= 1000 {
				c.omit("ppt.shapes", "comments of more than a thousand authors are left out")
				continue
			}
			a = len(authors.list)
			authors.list = append(authors.list, commentAuthor{name: name, initials: initials})
		}
		authors.list[a].last++
		// DateTimeStruct (2.12.4): year, month, day of the week, day, time.
		f := func(k int) int { return int(le.Uint16(atom[4+2*k:])) }
		date := ""
		if t := time.Date(f(0), time.Month(f(1)), f(3), f(4), f(5), f(6), f(7)*1e6, time.UTC); f(0) >= 1601 && f(0) <= 9999 && int(t.Month()) == f(1) {
			date = fmt.Sprintf(` dt="%s"`, t.Format("2006-01-02T15:04:05.000"))
		}
		x, y := int32(le.Uint32(atom[20:])), int32(le.Uint32(atom[24:]))
		entry := `<p:cm authorId="` + itoa(a) + `"` + date + ` idx="` + itoa(authors.list[a].last) + `"><p:pos x="` + itoa(int(x)) +
			`" y="` + itoa(int(y)) + `"/><p:text>` + esc(text) + `</p:text></p:cm>`
		if err := c.grow(len(entry)); err != nil {
			return err
		}
		b.WriteString(entry)
	}
	if b.Len() == 0 {
		return nil
	}
	part, err := c.add("/ppt/comments/comment"+itoa(i+1)+".xml", ctComments, pml("cmLst", "", b.String()))
	if err != nil {
		return err
	}
	_, err = c.relate(slide, relComments, part)
	return err
}

func (c *conversion) writeAuthors(main *opc.Part, authors *commentAuthors) error {
	if len(authors.list) == 0 {
		return nil
	}
	var b strings.Builder
	for i, a := range authors.list {
		b.WriteString(`<p:cmAuthor id="` + itoa(i) + `" name="` + esc(a.name) + `" initials="` + esc(a.initials) +
			`" lastIdx="` + itoa(a.last) + `" clrIdx="` + itoa(i) + `"/>`)
	}
	part, err := c.add("/ppt/commentAuthors.xml", ctAuthors, pml("cmAuthorLst", "", b.String()))
	if err != nil {
		return err
	}
	_, err = c.relate(main, relAuthors, part)
	return err
}

func (c *conversion) writeProperties() error {
	var streams [2][]byte
	found := false
	for i, name := range []string{propset.SummaryStreamName, propset.DocumentSummaryStreamName} {
		data, ok := c.f.summaries[name]
		if !ok {
			if e, stored := c.f.cfb.Stat(name); !stored || e.Storage {
				continue
			}
			var err error
			if data, err = c.f.cfb.ReadFile(name); err != nil {
				c.defect("ppt.properties", "a property set cannot be read")
				continue
			}
		}
		if propset.Damaged(data, propset.WithLimits(c.f.lim)) && !c.f.encrypted {
			c.defect("ppt.properties", "a property set is damaged")
		}
		streams[i], found = data, true
	}
	if !found {
		return nil
	}
	target, err := docprops.FromPackage(c.pkg, docprops.WithLimits(c.f.lim))
	if err != nil {
		return err
	}
	var losses diag.LossReport
	err = propset.ReadDocumentProperties(target, streams[0], streams[1], &losses, propset.WithLimits(c.f.lim))
	// A value the package cannot hold is a loss, not a failure.
	if err != nil || !losses.Lossless() {
		c.omit("ppt.properties", "document properties with no counterpart are left out")
	}
	return nil
}
